package registry

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/registry"
)

// running is a service with one task whose page answers.
func running(t *testing.T) (*world, string) {
	t.Helper()
	w := opened(t)
	id := w.admit()
	w.run(id)
	return w, id
}

func TestCancelIssuesATicketAndWritesNothing(t *testing.T) {
	w, id := running(t)
	saves, revision := w.disk.saves, w.read().Revision
	result := must[*CancelResult](t)(w.s.Cancel(background, CancelCommand{ID: id, TurnID: w.turnOf(id)}))
	if result.Ticket == "" || result.Revision != revision || w.disk.saves != saves {
		t.Fatalf("%+v", result)
	}
	quiet := w.admit()
	_, err := w.s.Cancel(background, CancelCommand{ID: quiet, TurnID: w.turnOf(quiet)})
	refused(t, err, registry.ErrIdle)
	_, err = w.s.Cancel(background, CancelCommand{ID: "other", TurnID: "other"})
	refused(t, err, registry.ErrMissing)
}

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

func TestARefusedResultKeepsItsTicket(t *testing.T) {
	w, id := running(t)
	ticket := w.ticket(id)
	w.disk.next = func(registry.Stored) error { return unsaved }
	refused(t, w.cancelled(ticket, registry.CancelConfirmed), ErrUnavailable)
	w.lifecycle(id, registry.Running)
	refused(t, w.cancelled(ticket, "other"), registry.ErrValue)
	if err := w.cancelled(ticket, registry.CancelConfirmed); err != nil {
		t.Fatal(err)
	}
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
