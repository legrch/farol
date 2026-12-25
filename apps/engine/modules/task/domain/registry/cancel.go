package registry

// CancelResult is what the page answered to a Cancel that may have clicked.
type CancelResult string

const (
	CancelConfirmed CancelResult = "cancelled"
	CancelUnknown   CancelResult = "outcome_unknown"
)

// Ticket names what a Cancel started on: the task and the admission that made
// it.
type Ticket struct{ TaskID, TurnID string }

// StartCancel issues the ticket a Cancel needs before it touches the page. Only
// work that is running is cancelled. An Agent that owes a result is not the
// page's to cancel: it has its own path.
func (r Registry) StartCancel(id string) (Ticket, error) {
	i := r.find(id)
	if i < 0 {
		return Ticket{}, ErrMissing
	}
	task := r.entries[i].task
	if task.Agent.pending() {
		return Ticket{}, ErrBusy
	}
	if task.Lifecycle != Running {
		return Ticket{}, ErrIdle
	}
	return Ticket{TaskID: id, TurnID: task.TurnID}, nil
}

// FinishCancel writes a Cancel's result. ErrStale means that the task is of
// another admission than the ticket: it is reported to whoever asked, and
// nothing is written.
func (r Registry) FinishCancel(ticket Ticket, result CancelResult) (Registry, error) {
	if result != CancelConfirmed && result != CancelUnknown {
		return r, ErrValue
	}
	return r.change(ticket.TaskID, func(e *entry) (uint64, error) {
		if e.task.TurnID != ticket.TurnID {
			return 0, ErrStale
		}
		if result == CancelConfirmed {
			return e.move(Cancelled), nil
		}
		return e.move(Unknown), nil
	})
}
