package registry

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

func TestATicketWritesOnce(t *testing.T) {
	w, id := running(t)
	ticket := w.ticket(id)
	if err := w.cancelled(ticket, turn.CancelUnknown); err != nil {
		t.Fatal(err)
	}
	refused(t, w.cancelled(ticket, turn.CancelConfirmed), domain.ErrStale)
	w.lifecycle(id, conversation.Unknown)
	refused(t, w.cancelled("never issued", turn.CancelConfirmed), domain.ErrStale)
}

func TestANewerTicketReplacesTheOlder(t *testing.T) {
	w, id := running(t)
	older, newer := w.ticket(id), w.ticket(id)
	refused(t, w.cancelled(older, turn.CancelConfirmed), domain.ErrStale)
	if err := w.cancelled(newer, turn.CancelConfirmed); err != nil {
		t.Fatal(err)
	}
	w.lifecycle(id, conversation.Cancelled)
}

func TestARefusedResultKeepsItsTicket(t *testing.T) {
	w, id := running(t)
	ticket := w.ticket(id)
	w.disk.next = func(conversation.Stored) error { return unsaved }
	refused(t, w.cancelled(ticket, turn.CancelConfirmed), ErrUnavailable)
	w.lifecycle(id, conversation.Running)
	refused(t, w.cancelled(ticket, "other"), domain.ErrConversationValue)
	if err := w.cancelled(ticket, turn.CancelConfirmed); err != nil {
		t.Fatal(err)
	}
	w.lifecycle(id, conversation.Cancelled)
}

func TestTheTicketOfAClosedTaskIsGone(t *testing.T) {
	w, id := running(t)
	ticket := w.ticket(id)
	must[*RemoveTaskResult](t)(w.s.RemoveTask(background, RemoveTaskCommand{
		ID:     id,
		TurnID: w.turnOf(id),
	}))
	refused(t, w.cancelled(ticket, turn.CancelConfirmed), domain.ErrStale)
	if len(w.s.tickets) != 0 {
		t.Fatal(w.s.tickets)
	}
}
