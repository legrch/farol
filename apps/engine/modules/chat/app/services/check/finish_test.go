package check

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/check"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

var stopped = check.Page{Phase: "not_attempted", Event: "CHATGPT_SUBMIT_UNAVAILABLE"}

func TestAResultIsKeptAsWhatIsKnownOfItsSend(t *testing.T) {
	for _, intended := range []bool{false, true} {
		s, e := begun(t)
		if intended {
			if _, err := s.Intent(ctx, IntentCommand{ID: one}); err != nil {
				t.Fatal(err)
			}
			e.done = nil
		}
		if got, err := s.Finish(ctx, FinishCommand{ID: other, Page: stopped}); got != nil || err != ErrUnavailable {
			t.Fatal(got, err)
		}
		got, err := s.Finish(ctx, FinishCommand{ID: one, Page: stopped})
		if err != nil || got.Record.ID != one || e.intended != intended || e.result != (operation.Result{State: operation.FailedBeforeSubmit, Code: stopped.Event}) {
			t.Fatal(got, err, e)
		}
		did(t, e, "retain")
		// It is kept once, permits nothing more and lets the next one begin.
		if _, err := s.Finish(ctx, FinishCommand{ID: one, Page: stopped}); err != ErrUnavailable {
			t.Fatal(err)
		}
		if _, err := s.Intent(ctx, IntentCommand{ID: one}); err != ErrUnavailable {
			t.Fatal(err)
		}
		if err := begin(s, other); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAResultThatWasNotKeptEndsTheChecks(t *testing.T) {
	for _, fault := range []error{refused, unknown} {
		s, e := begun(t)
		e.fail["retain"] = fault
		if got, err := s.Finish(ctx, FinishCommand{ID: one, Page: stopped}); got != nil || err != fault {
			t.Fatal(got, err)
		}
		if _, err := s.Finish(ctx, FinishCommand{ID: one, Page: stopped}); err != ErrUnconfirmed {
			t.Fatal(err)
		}
		if err := begin(s, other); err != ErrUnavailable {
			t.Fatal(err)
		}
		did(t, e, "retain")
	}
}

func TestAnUnansweredClickIsKeptOnceAsUnknown(t *testing.T) {
	s, e := begun(t)
	if got, err := s.Intent(ctx, IntentCommand{ID: one}); err != nil || !got.Granted {
		t.Fatal(got, err)
	}
	cmd := FinishCommand{ID: one, Page: check.Page{Phase: "awaiting_acknowledgement", Event: "throw"}}
	if _, err := s.Finish(ctx, cmd); err != nil || !e.intended || e.result.State != operation.OutcomeUnknown || e.result.Code != "CHATGPT_TASK_ERROR" {
		t.Fatal(e.result, err)
	}
	if _, err := s.Intent(ctx, IntentCommand{ID: one}); err != ErrUnavailable {
		t.Fatal(err)
	}
	if _, err := s.Finish(ctx, cmd); err != ErrUnavailable {
		t.Fatal(err)
	}
	did(t, e, "intent", "retain")
}
