package registry

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/registry"
)

// turn is a thread's task with the turn of epoch 1 in flight.
func turn(t *testing.T) *world {
	t.Helper()
	w := opened(t)
	w.thread("t")
	w.begin("t", 1)
	w.launch("t", 1)
	return w
}

func TestCancelIssuesATicketAndWritesNothing(t *testing.T) {
	w := turn(t)
	saves, revision := w.disk.saves, w.read().Revision
	result := must[*CancelResult](t)(w.s.Cancel(background, CancelCommand{ID: "t", TurnID: w.turnOf("t"), Epoch: 1}))
	if result.Ticket == "" || result.Revision != revision || w.disk.saves != saves {
		t.Fatalf("%+v", result)
	}
	w.settle("t", 1, registry.TurnCompleted)
	_, err := w.s.Cancel(background, CancelCommand{ID: "t", TurnID: w.turnOf("t"), Epoch: 1})
	refused(t, err, registry.ErrIdle)
	_, err = w.s.Cancel(background, CancelCommand{ID: "other", TurnID: w.turnOf("other"), Epoch: 1})
	refused(t, err, registry.ErrMissing)
}

func TestALateCancelNeverTouchesTheNextTurn(t *testing.T) {
	for _, result := range []registry.CancelResult{registry.CancelConfirmed, registry.CancelUnknown} {
		w := turn(t)
		ticket := w.ticket("t", 1)
		w.settle("t", 1, registry.TurnCompleted)
		w.begin("t", 2)
		w.launch("t", 2)
		// Whatever epoch the late result is reported with.
		refused(t, w.cancelled(ticket, 2, result), registry.ErrStale)
		refused(t, w.cancelled(ticket, 1, result), registry.ErrStale)
		w.lifecycle("t", registry.Running)
		w.settle("t", 2, registry.TurnCompleted)
		w.lifecycle("t", registry.Idle)
	}
}

func TestACancelBetweenBeginAndLaunchStands(t *testing.T) {
	w := opened(t)
	w.thread("t")
	w.begin("t", 1)
	if err := w.cancelled(w.ticket("t", 1), 1, registry.CancelConfirmed); err != nil {
		t.Fatal(err)
	}
	w.launch("t", 1)
	w.lifecycle("t", registry.Cancelled)
	// The aborted turn settles as unknown and writes nothing over the Cancel.
	w.settle("t", 1, registry.TurnUnknown)
	w.lifecycle("t", registry.Cancelled)

	w.begin("t", 2)
	if err := w.cancelled(w.ticket("t", 2), 2, registry.CancelUnknown); err != nil {
		t.Fatal(err)
	}
	w.launch("t", 2)
	w.settle("t", 2, registry.TurnCompleted)
	w.lifecycle("t", registry.Unknown)
}

func TestATicketWritesOnce(t *testing.T) {
	w := turn(t)
	ticket := w.ticket("t", 1)
	if err := w.cancelled(ticket, 1, registry.CancelUnknown); err != nil {
		t.Fatal(err)
	}
	refused(t, w.cancelled(ticket, 1, registry.CancelConfirmed), registry.ErrStale)
	w.lifecycle("t", registry.Unknown)
	refused(t, w.cancelled("never issued", 1, registry.CancelConfirmed), registry.ErrStale)
}

func TestANewerTicketReplacesTheOlder(t *testing.T) {
	w := turn(t)
	older, newer := w.ticket("t", 1), w.ticket("t", 1)
	refused(t, w.cancelled(older, 1, registry.CancelConfirmed), registry.ErrStale)
	if err := w.cancelled(newer, 1, registry.CancelConfirmed); err != nil {
		t.Fatal(err)
	}
	w.lifecycle("t", registry.Cancelled)
}

func TestARefusedResultKeepsItsTicket(t *testing.T) {
	w := turn(t)
	ticket := w.ticket("t", 1)
	w.disk.next = func(registry.Stored) error { return unsaved }
	refused(t, w.cancelled(ticket, 1, registry.CancelConfirmed), ErrUnavailable)
	w.lifecycle("t", registry.Running)
	refused(t, w.cancelled(ticket, 1, "other"), registry.ErrValue)
	if err := w.cancelled(ticket, 1, registry.CancelConfirmed); err != nil {
		t.Fatal(err)
	}
	w.lifecycle("t", registry.Cancelled)
}

func TestTheTicketOfAClosedThreadCannotReachItsNextAdmission(t *testing.T) {
	w := turn(t)
	ticket := w.ticket("t", 1)
	must[*RemoveResult](t)(w.s.Remove(background, RemoveCommand{ID: "t", TurnID: w.turnOf("t")}))
	// The new route counts its epochs from the start again.
	w.thread("t")
	w.begin("t", 1)
	w.launch("t", 1)
	refused(t, w.cancelled(ticket, 1, registry.CancelConfirmed), registry.ErrStale)
	w.lifecycle("t", registry.Running)
	if len(w.s.tickets) != 0 {
		t.Fatal(w.s.tickets)
	}
}
