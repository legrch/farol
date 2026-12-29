package registry

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/registry"
)

func TestATicketWritesOnce(t *testing.T) {
	w, id := running(t)
	ticket := w.ticket(id)
	if err := w.cancelled(ticket, registry.CancelUnknown); err != nil {
		t.Fatal(err)
	}
	refused(t, w.cancelled(ticket, registry.CancelConfirmed), registry.ErrStale)
	w.lifecycle(id, registry.Unknown)
	refused(t, w.cancelled("never issued", registry.CancelConfirmed), registry.ErrStale)
}

func TestANewerTicketReplacesTheOlder(t *testing.T) {
	w, id := running(t)
	older, newer := w.ticket(id), w.ticket(id)
	refused(t, w.cancelled(older, registry.CancelConfirmed), registry.ErrStale)
	if err := w.cancelled(newer, registry.CancelConfirmed); err != nil {
		t.Fatal(err)
	}
	w.lifecycle(id, registry.Cancelled)
}

func TestAcceptedResultKeepsItsPlace(t *testing.T) {
	w, id := running(t)
	ticket := w.ticket(id)
	refused(t, w.cancelled(ticket, "other"), registry.ErrValue)
	w.disk.next = func(registry.Stored) error { return unsaved }
	got := must[*CancelledResult](t)(w.s.Cancelled(background, CancelledCommand{Ticket: ticket, Result: registry.CancelConfirmed}))
	if !got.Pending || got.Task.Lifecycle != registry.Unknown {
		t.Fatal(got)
	}
	refused(t, w.cancelled(ticket, registry.CancelUnknown), registry.ErrStale)
	w.disk.next = func(registry.Stored) error { return unsaved }
	_, err := w.s.Cancel(background, CancelCommand{ID: id, TurnID: w.turnOf(id)})
	refused(t, err, ErrUnavailable)
	must[*DrainResult](t)(w.s.Drain(background, DrainCommand{}))
	w.lifecycle(id, registry.Cancelled)
}

func TestTheTicketOfAClosedTaskIsGone(t *testing.T) {
	w, id := running(t)
	ticket := w.ticket(id)
	must[*RemoveResult](t)(w.s.Remove(background, RemoveCommand{ID: id, TurnID: w.turnOf(id)}))
	refused(t, w.cancelled(ticket, registry.CancelConfirmed), registry.ErrStale)
	if len(w.s.tickets) != 0 {
		t.Fatal(w.s.tickets)
	}
}
