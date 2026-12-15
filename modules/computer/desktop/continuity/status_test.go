package continuity

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	continuitysvc "github.com/legrch/farol/modules/computer/app/services/continuity"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	journal "github.com/legrch/farol/modules/computer/domain/journal"
	"github.com/legrch/farol/transport/desktop"
)

type custodyFixture struct {
	state          journal.Custody
	qualified      bool
	inspections    int
	qualifications int
}

func (f *custodyFixture) TransitionStatus(context.Context) (journal.Custody, error) {
	f.inspections++
	return f.state, nil
}

func (f *custodyFixture) CurrentContinuityQualified(context.Context) error {
	f.qualifications++
	if !f.qualified {
		return workspacect.StoreUnavailable()
	}
	return nil
}

func methodOver(t *testing.T, f *custodyFixture) desktop.Method {
	t.Helper()
	service, err := continuitysvc.New(f)
	if err != nil {
		t.Fatal(err)
	}
	return ForOwner(service).Methods()["computer.continuity.status"]
}

func TestContinuityStatusNoAuthorityOrHistoricalDeliveryClaim(t *testing.T) {
	f := &custodyFixture{state: journal.Custody{Present: true, Restricted: true, Delivery: "not_recorded", Journal: journal.Journal{Entries: []journal.Entry{{Request: journal.Request{OperationID: "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"}, Phase: journal.WithdrawIntent}}}}}
	method := methodOver(t, f)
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

func TestStatusRefusesAnOperationIdentityBeforeTheCustodyIsRead(t *testing.T) {
	f := &custodyFixture{state: journal.Custody{Delivery: "not_recorded"}}
	out, err := methodOver(t, f).Handle(context.Background(), desktop.Request{OperationID: "op-1", Body: json.RawMessage(`{}`)})
	if err != nil || out == nil || out.Status != "refused" || f.inspections != 0 {
		t.Fatalf("%+v %v inspections=%d", out, err, f.inspections)
	}
}

func TestStatusWithoutAnOwnerIsStoreUnavailable(t *testing.T) {
	for name, adapter := range map[string]*Adapter{"nil owner": New(nil), "typed nil service": ForOwner(nil)} {
		out, err := adapter.Methods()["computer.continuity.status"].Handle(context.Background(), desktop.Request{Body: json.RawMessage(`{}`)})
		var failure *workspacect.Failure
		if out != nil || !errors.As(err, &failure) || failure.Code != "COMPUTER_AUTHORITY_STORE_UNAVAILABLE" {
			t.Fatalf("%s: %+v %v", name, out, err)
		}
	}
}

func TestMethodsAreSerialized(t *testing.T) {
	method, ok := New(nil).Methods()["computer.continuity.status"]
	if !ok || method.Handle == nil || method.Concurrent {
		t.Fatalf("not registered as a serialized method: %+v", method)
	}
}
