package conversation

import (
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// StartCancel issues the ticket a Cancel needs before it touches the page. Only
// work that is running is cancelled.
func (r Registry) StartCancel(id string) (turn.Ticket, error) {
	i := r.find(id)
	if i < 0 {
		return turn.Ticket{}, domain.ErrConversationMissing
	}
	task := r.entries[i].task
	if task.Lifecycle != Running {
		return turn.Ticket{}, domain.ErrIdle
	}
	return turn.Ticket{
		TaskID: id,
		TurnID: task.TurnID,
	}, nil
}

// FinishCancel writes a Cancel's result. domain.ErrStale means that the task is of
// another admission than the ticket: it is reported to whoever asked, and
// nothing is written.
func (r Registry) FinishCancel(ticket turn.Ticket, result turn.CancelResult) (Registry, error) {
	if !result.Valid() {
		return r, domain.ErrConversationValue
	}
	return r.change(ticket.TaskID, func(e *entry) (uint64, error) {
		if e.task.TurnID != ticket.TurnID {
			return 0, domain.ErrStale
		}
		if result == turn.CancelConfirmed {
			return e.move(Cancelled), nil
		}
		return e.move(Unknown), nil
	})
}
