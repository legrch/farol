package conversation

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

func cancel(t *testing.T, r Registry) turn.Ticket {
	t.Helper()
	found, err := r.StartCancel("task-1")
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func is(t *testing.T, r Registry, want Lifecycle) {
	t.Helper()
	if task, _ := r.Tab("task-1"); task.Lifecycle != want {
		t.Fatalf("lifecycle %q, want %q", task.Lifecycle, want)
	}
}

func TestACancelWritesWhatThePageAnswered(t *testing.T) {
	r := atLifecycle(t, Running)
	given := cancel(t, r)
	if given != (turn.Ticket{
		TaskID: "task-1",
		TurnID: "turn-1",
	}) {
		t.Fatalf("%+v", given)
	}
	cancelled := ok(t)(r.FinishCancel(given, turn.CancelConfirmed))
	is(t, cancelled, Cancelled)
	is(t, ok(t)(cancelled.FinishCancel(given, turn.CancelUnknown)), Unknown)
	is(t, ok(t)(r.FinishCancel(given, turn.CancelUnknown)), Unknown)
}

// Its click may have run, so an idle page does not say how the work ended.
func TestAnUnknownCancelStaysUnknownOverAnIdlePage(t *testing.T) {
	r := atLifecycle(t, Running)
	r = ok(t)(r.FinishCancel(cancel(t, r), turn.CancelUnknown))
	is(t, ok(t)(r.Observe("task-1", ActivityIdle)), Unknown)
}

func TestACancelOfAnotherAdmissionWritesNothing(t *testing.T) {
	r := atLifecycle(t, Running)
	old := cancel(t, r)
	closed := ok(t)(r.Close("task-1"))
	refused(t, closed, domain.ErrConversationMissing)(closed.FinishCancel(old, turn.CancelConfirmed))
	again := ok(t)(ok(t)(closed.AdmitOwner("task-1", "session-1", "turn-again")).Observe("task-1", ActivityRunning))
	refused(t, again, domain.ErrStale)(again.FinishCancel(old, turn.CancelConfirmed))
	refused(t, again, domain.ErrStale)(again.FinishCancel(old, turn.CancelUnknown))
}

func TestOnlyRunningWorkIsCancelled(t *testing.T) {
	want := func(r Registry, expected error) {
		t.Helper()
		if _, err := r.StartCancel("task-1"); err != expected {
			t.Fatalf("%v, want %v", err, expected)
		}
	}
	for _, lifecycle := range lifecycles {
		if lifecycle != Running {
			want(atLifecycle(t, lifecycle), domain.ErrIdle)
		}
	}
	r := atLifecycle(t, Running)
	want(r, nil)
	if _, err := r.StartCancel("missing"); err != domain.ErrConversationMissing {
		t.Fatal(err)
	}
}

func TestRefusesACancelResultItDoesNotKnow(t *testing.T) {
	r := atLifecycle(t, Running)
	refused(t, r, domain.ErrConversationValue)(r.FinishCancel(cancel(t, r), "not_running"))
}
