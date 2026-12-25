package check

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

var ended = operation.Result{State: operation.Completed, Deltas: 2, Characters: 9}

func TestAResultIsKeptAsWhatIsKnownOfItsSend(t *testing.T) {
	for _, intended := range []bool{false, true} {
		s, e := begun(t)
		if intended {
			if _, err := s.Intent(ctx, IntentCommand{ID: one}); err != nil {
				t.Fatal(err)
			}
			e.done = nil
		}
		if got, err := s.Finish(ctx, FinishCommand{ID: other, Result: ended}); got != nil || err != ErrUnavailable {
			t.Fatal(got, err)
		}
		got, err := s.Finish(ctx, FinishCommand{ID: one, Result: ended})
		if err != nil || got.Record.ID != one || e.intended != intended || e.result != ended {
			t.Fatal(got, err, e)
		}
		did(t, e, "retain")
		// It is kept once, permits nothing more and lets the next one begin.
		if _, err := s.Finish(ctx, FinishCommand{ID: one, Result: ended}); err != ErrUnavailable {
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
		if got, err := s.Finish(ctx, FinishCommand{ID: one, Result: ended}); got != nil || err != fault {
			t.Fatal(got, err)
		}
		if _, err := s.Finish(ctx, FinishCommand{ID: one, Result: ended}); err != ErrUnconfirmed {
			t.Fatal(err)
		}
		if err := begin(s, other); err != ErrUnavailable {
			t.Fatal(err)
		}
		did(t, e, "retain")
	}
}
