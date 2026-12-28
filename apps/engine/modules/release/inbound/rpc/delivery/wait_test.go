package delivery

import (
	"context"
	"encoding/json"
	"strconv"
	"testing"
	"testing/synctest"
	"time"

	owner "github.com/legrch/farol/apps/engine/modules/release/app/services/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/app/services/sweep"
	"github.com/legrch/farol/apps/engine/modules/release/app/services/work"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
	wire "github.com/legrch/farol/gen/desktop/v1"
	releasev1 "github.com/legrch/farol/gen/release/v1"
	"github.com/legrch/farol/gen/release/v1/releasev1connect"
	"github.com/legrch/farol/pkg/envelope"
)

func TestWaitTellsWhatMoved(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld()
		w.bring = func(_ context.Context, received func(int64)) error {
			received(1)
			time.Sleep(time.Second)
			received(2)
			time.Sleep(time.Second)
			return nil
		}
		w.open = func(context.Context) error { time.Sleep(time.Minute); return nil }
		d := w.desktop(t)
		d.found()
		began := time.Now()
		id := d.start("download", chosen)
		for _, want := range []struct {
			state, stage, received string
			by                     time.Duration
		}{
			{"running", "transferring", "1", 0},
			{"running", "transferring", "2", 1250 * time.Millisecond},
			{"running", "verifying", "2", 2 * time.Second},
			// Nothing moves: each wait ends at its own deadline.
			{"running", "verifying", "2", 12 * time.Second},
			{"running", "verifying", "2", 22 * time.Second},
		} {
			got := d.next(id)
			if at := time.Since(began); got.State != want.state || text(got.Stage) != want.stage || text(got.ReceivedBytes) != want.received || at > want.by+250*time.Millisecond {
				t.Errorf("%s %s %s after %s, want %+v", got.State, text(got.Stage), text(got.ReceivedBytes), at, want)
			}
		}
		for d.next(id).State == "running" {
		}
		// A lost answer is asked for again.
		if state := d.next(id); state.State != "done" || time.Since(began) > 63*time.Second {
			t.Errorf("%+v after %s", state, time.Since(began))
		}
	})
}

func TestWaitIsForTheLastWorkAndABoundedTime(t *testing.T) {
	d := newWorld().desktop(t)
	in := func(after time.Duration) string { return strconv.FormatInt(time.Now().Add(after).UnixMilli(), 10) }
	if out := d.call("wait", map[string]any{"work": "none", "deadlineMillis": in(time.Second)}); out.Status != "refused" {
		t.Errorf("%+v", out)
	}
	first := d.start("settle", starting)
	for _, after := range []time.Duration{-time.Second, time.Minute} {
		if out := d.call("wait", map[string]any{"work": first, "deadlineMillis": in(after)}); out.Status != "refused" {
			t.Errorf("a deadline %s away: %+v", after, out)
		}
	}
	for d.next(first).State == "running" {
	}
	d.do("settle", starting)
	if out := d.call("wait", map[string]any{"work": first, "deadlineMillis": in(time.Second)}); out.Code != "update_delivery_other_work" {
		t.Errorf("%+v", out)
	}
}

func TestAStateIsOneOfTheWire(t *testing.T) {
	for want, at := range map[string]*work.WaitResult{
		`{"state":"running"}`: {State: work.Running},
		`{"state":"running","stage":"transferring","receivedBytes":"0"}`: {State: work.Running, Stage: work.Transferring},
		`{"state":"done","result":{}}`:                                   {State: work.Done, Result: &owner.DiscardResult{}},
		`{"state":"failed","code":"UPDATE_DISK_FULL","unknown":false}`:   {State: work.Failed, Failure: delivery.Refuse(delivery.NoRoom)},
		`{"state":"failed","stage":"transferring","receivedBytes":"7","code":"UPDATE_DISK_FULL","reason":"why","unknown":true,"retryAt":"1700"}`: {
			State: work.Failed, Stage: work.Transferring, Received: 7, Failure: &delivery.Failure{Code: delivery.NoRoom, Reason: "why", RetryAt: 1700, Unknown: true},
		},
		// The exact bytes of a result, with what JSON for a page escapes.
		`{"state":"done","result":{"handle":"/a\u003cb\u003e","downloadId":"` + digest[:32] + `"}}`: {State: work.Done, Result: &owner.DownloadResult{Handle: "/a<b>", ID: digest[:32]}},
		// Text that is not valid is replaced.
		`{"state":"failed","code":"UPDATE_DISK_FULL","reason":"a�","unknown":false}`: {State: work.Failed, Failure: &delivery.Failure{Code: delivery.NoRoom, Reason: "a\xff"}},
	} {
		if got := told(t, at); got != want {
			t.Errorf("%s, want %s", got, want)
		}
	}
}

// standing is a service whose work is where a test says.
type standing struct {
	releasev1connect.DeliveryServiceHandler
	at *work.WaitResult
}

func (s standing) Wait(context.Context, *releasev1.DeliveryWait) (*releasev1.DeliveryState, error) {
	return stateOf(s.at), nil
}

// told is the answer of a wait, as the desktop gets it.
func told(t *testing.T, at *work.WaitResult) string {
	t.Helper()
	out, err := methodsOf(t, standing{at: at})["release.delivery.wait"].Handle(t.Context(), envelope.Request{Body: json.RawMessage(`{"work":"w","deadlineMillis":"1"}`)})
	if err != nil || out.Status != "ok" {
		t.Fatal(out, err)
	}
	return string(out.Data)
}

func TestEveryResultIsWrittenInItsShape(t *testing.T) {
	id := digest[:32]
	for shape, results := range map[string][]any{
		"ReleaseDeliveryFound":    {&owner.FindResult{}, &owner.FindResult{Candidate: &selection.Candidate{Manifest: manifest}}},
		"ReleaseDeliveryStaged":   {&owner.DownloadResult{Handle: "/h", ID: id}},
		"ReleaseDeliveryRetained": {&owner.RetainResult{Record: digest}, &owner.PrepareResult{Record: digest}, &owner.UnprepareResult{Record: digest}},
		"ReleaseDeliveryLaunched": {&owner.LaunchResult{Outcome: "accepted"}, &owner.LaunchResult{Outcome: "blocked", Code: "C", Reason: "r", Record: digest}},
		"ReleaseDeliverySettled":  {&owner.SettleResult{Outcome: owner.Idle}},
		"ReleaseDeliverySwept":    {&sweep.NextResult{More: true, Kept: []string{"k"}}},
		"Empty":                   {&owner.VerifyResult{App: "/a"}, &owner.DiscardResult{}, &owner.ReclaimResult{}},
	} {
		for _, result := range results {
			if got, err := written(result); err != nil || wire.Validate(shape, got) != nil {
				t.Errorf("%T: %s %v", result, got, err)
			}
		}
	}
}

// What was done and cannot be told is no refusal: the start after it judges the disk.
func TestAResultThatCannotBeWrittenIsUnknown(t *testing.T) {
	for name, result := range map[string]any{
		"none": nil, "another": struct{}{}, "broken": &owner.SettleResult{Outcome: owner.Offered, Manifest: []byte("{")},
		// Good JSON that the desktop would not take.
		"a record": &owner.RetainResult{Record: "digest"}, "a handle": &owner.DownloadResult{ID: digest[:32]},
		"an outcome": &owner.LaunchResult{Outcome: "launched"}, "no outcome": &owner.SettleResult{},
	} {
		got := told(t, &work.WaitResult{State: work.Done, Result: result})
		if want := `{"state":"failed","code":"` + string(delivery.StagingUnknown) + `","unknown":true}`; got != want {
			t.Errorf("%s: %s", name, got)
		}
	}
}
