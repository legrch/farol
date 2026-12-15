package boot

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	journal "github.com/legrch/farol/modules/computer/domain/journal"
	accessrepo "github.com/legrch/farol/modules/computer/infra/repos/access"
	"github.com/legrch/farol/transport/desktop"
)

type continuityStatusStore struct {
	computerIngressStore
	state          accessrepo.TransitionState
	readErr        error
	qualified      bool
	inspections    int
	qualifications int
}

func (f *continuityStatusStore) TransitionStatus(context.Context) (accessrepo.TransitionState, error) {
	f.inspections++
	if f.readErr != nil {
		return accessrepo.TransitionState{}, f.readErr
	}
	return f.state, nil
}
func (f *continuityStatusStore) CurrentContinuityStatus(context.Context) (accessrepo.CurrentTransitionReceipt, error) {
	f.qualifications++
	if !f.qualified {
		return accessrepo.CurrentTransitionReceipt{}, workspacect.StoreUnavailable()
	}
	return accessrepo.CurrentTransitionReceipt{OperationID: "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"}, nil
}
func TestContinuityStatusNoAuthorityOrHistoricalDeliveryClaim(t *testing.T) {
	f := &continuityStatusStore{state: accessrepo.TransitionState{Present: true, Restricted: true, Delivery: "not_recorded", Journal: journal.Journal{Entries: []journal.Entry{{Request: journal.Request{OperationID: "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"}, Phase: journal.WithdrawIntent}}}}}
	s := &ComputerIngress{store: f}
	method := s.ownerMethods()["computer.continuity.status"]
	response, err := method.Handle(context.Background(), desktop.Request{Body: json.RawMessage(`{}`)})
	if err != nil || response.Status != "ok" {
		t.Fatal("pending WAL not inspectable", err, response)
	}
	var v map[string]any
	if json.Unmarshal(response.Data, &v) != nil || v["restricted"] != true || v["currentQualified"] != false || v["pendingOperationId"] != "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa" || v["delivery"] != "not_recorded" || f.qualifications != 0 {
		t.Fatal("pending WAL misreported", v)
	}
	for _, input := range []string{`{"operationId":"no"}`, `{"admin":true}`, `null`, `[]`} {
		denied, e := method.Handle(context.Background(), desktop.Request{Body: json.RawMessage(input)})
		if e != nil || denied.Status != "refused" {
			t.Fatalf("unexpected input %q admitted: %+v, %v", input, denied, e)
		}
	}
	f.state.Restricted = false
	f.state.Journal.Entries[0].Phase = journal.Committed
	f.qualified = false
	response, err = method.Handle(context.Background(), desktop.Request{Body: json.RawMessage(`{}`)})
	if err != nil || response.Status != "ok" {
		t.Fatal(err)
	}
	v = nil
	if json.Unmarshal(response.Data, &v) != nil || v["currentQualified"] != false || v["restricted"] != false || v["pendingOperationId"] != nil {
		t.Fatal("historical certificate counted as live", v)
	}
	f.qualified = true
	response, err = method.Handle(context.Background(), desktop.Request{Body: json.RawMessage(`{}`)})
	if err != nil || response.Status != "ok" {
		t.Fatal(err)
	}
	v = nil
	if json.Unmarshal(response.Data, &v) != nil || v["currentQualified"] != true {
		t.Fatal("current-qualified observation", v)
	}
}

func TestContinuityStatusPinsExactOutcomes(t *testing.T) {
	const id1, id2 = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa", "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"
	entry := func(id string, phase journal.Phase) journal.Entry {
		return journal.Entry{Request: journal.Request{OperationID: id}, Phase: phase}
	}
	state := func(restricted, present bool, entries ...journal.Entry) accessrepo.TransitionState {
		return accessrepo.TransitionState{Present: present, Restricted: restricted, Delivery: "not_recorded", Journal: journal.Journal{Entries: entries}}
	}
	call := func(f *continuityStatusStore, ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
		return (&ComputerIngress{store: f}).Methods()["computer.continuity.status"].Handle(ctx, r)
	}
	body := desktop.Request{Body: json.RawMessage(`{}`)}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	readFailure := errors.New("read failed")

	for name, r := range map[string]desktop.Request{
		"operation id":   {OperationID: "op-1", Body: json.RawMessage(`{}`)},
		"invalid json":   {Body: json.RawMessage(`{`)},
		"schema invalid": {Body: json.RawMessage(`{"admin":true}`)},
	} {
		f := &continuityStatusStore{state: state(false, true)}
		out, err := call(f, context.Background(), r)
		if err != nil || out == nil || out.Status != "refused" || out.Code != "invalid_ingress_request" || f.inspections != 0 {
			t.Fatalf("%s: %+v %v inspections=%d", name, out, err, f.inspections)
		}
	}

	unavailable := func(name string, out *desktop.Outcome, err error) {
		t.Helper()
		var failure *workspacect.Failure
		if out != nil || !errors.As(err, &failure) || failure.Code != "COMPUTER_AUTHORITY_STORE_UNAVAILABLE" || failure.Source != "authority-store" {
			t.Fatalf("%s: %+v %v", name, out, err)
		}
	}
	out, err := call(&continuityStatusStore{state: state(false, true)}, cancelled, body)
	unavailable("cancelled", out, err)
	out, err = call(&continuityStatusStore{state: state(false, true), readErr: readFailure}, context.Background(), body)
	if out != nil || err != readFailure {
		t.Fatalf("store read error: %+v %v", out, err)
	}
	f := &continuityStatusStore{state: state(true, true, entry(id1, journal.Intent), entry(id2, journal.Prepared))}
	out, err = call(f, context.Background(), body)
	unavailable("two pending", out, err)
	f = &continuityStatusStore{state: accessrepo.TransitionState{Present: true, Delivery: "recorded"}}
	out, err = call(f, context.Background(), body)
	unavailable("delivery recorded", out, err)

	for _, c := range []struct {
		name      string
		state     accessrepo.TransitionState
		qualified bool
		want      string
		probes    int
	}{
		{"one pending", state(true, true, entry(id1, journal.WithdrawIntent)), true,
			`{"present":true,"restricted":true,"currentQualified":false,"entryCount":1,"delivery":"not_recorded","pendingOperationId":"` + id1 + `","pendingPhase":"withdraw_intent"}`, 0},
		{"restricted", state(true, true, entry(id1, journal.Committed)), true,
			`{"present":true,"restricted":true,"currentQualified":false,"entryCount":1,"delivery":"not_recorded"}`, 0},
		{"present qualified", state(false, true, entry(id1, journal.Committed)), true,
			`{"present":true,"restricted":false,"currentQualified":true,"entryCount":1,"delivery":"not_recorded"}`, 1},
		{"present unqualified", state(false, true, entry(id1, journal.Committed)), false,
			`{"present":true,"restricted":false,"currentQualified":false,"entryCount":1,"delivery":"not_recorded"}`, 1},
		{"absent", state(false, false), true,
			`{"present":false,"restricted":false,"currentQualified":false,"entryCount":0,"delivery":"not_recorded"}`, 0},
	} {
		f := &continuityStatusStore{state: c.state, qualified: c.qualified}
		out, err := call(f, context.Background(), body)
		if err != nil || out == nil || out.Status != "ok" || string(out.Data) != c.want || f.qualifications != c.probes {
			t.Fatalf("%s: %+v %v probes=%d\n got %s\nwant %s", c.name, out, err, f.qualifications, out.Data, c.want)
		}
	}
}
