package registry

// The turns Farol submits are told apart by the page-turn epoch of the task's
// route: a counter that only increases, advanced when a turn is admitted, and 0
// while none was. A turn's end and a Cancel of that turn can arrive in either
// order, and the epoch, not the timing, decides what each may write:
//   - a confirmed Cancel keeps the task cancelled, and that turn's end writes
//     nothing;
//   - a turn that settled on its own keeps its result;
//   - an unconfirmed Cancel of a turn in flight (its click may have run) keeps
//     the task unknown, and that turn's end writes unknown, never idle;
//   - a Cancel whose epoch another turn replaced writes nothing.

// turn is what this run knows of the task's latest page turn. It is never
// stored.
type turn struct {
	epoch                             uint64
	settled, cancelled, cancelUnknown bool
}

// at is the record of the turn at an epoch, a clean one for a newer epoch.
func (t turn) at(epoch uint64) turn {
	if t.epoch == epoch {
		return t
	}
	return turn{epoch: epoch}
}

// TurnResult is how a submitted turn ended.
type TurnResult string

const (
	TurnCompleted TurnResult = "completed"
	TurnUnknown   TurnResult = "outcome_unknown"
)

// CancelResult is what the page answered to a Cancel that may have clicked.
type CancelResult string

const (
	CancelConfirmed CancelResult = "cancelled"
	CancelUnknown   CancelResult = "outcome_unknown"
)

// Ticket names what a Cancel started on: the task, the admission that made it
// (a closed thread can be admitted again, with a route whose epochs restart) and
// the epoch.
type Ticket struct {
	TaskID, TurnID string
	Epoch          uint64
	// InFlight: a turn of that epoch had not settled.
	InFlight bool
	// Settled: it had, and its result stands.
	Settled bool
}

// Begin puts an admitted turn of a task in flight. A record that a Cancel
// already opened for the epoch, during the admission, is kept.
func (r Registry) Begin(id string, epoch uint64) (Registry, error) {
	if epoch == 0 {
		return r, ErrValue
	}
	return r.change(id, func(e *entry) (uint64, error) {
		if epoch < e.turn.epoch {
			return 0, ErrStale
		}
		e.turn = e.turn.at(epoch)
		steps := e.move(Running)
		if !e.inFlight {
			e.inFlight = true
			steps++
		}
		return steps, nil
	})
}

// Settle ends the turn at the route's epoch.
func (r Registry) Settle(id string, epoch uint64, result TurnResult) (Registry, error) {
	if result != TurnCompleted && result != TurnUnknown {
		return r, ErrValue
	}
	return r.change(id, func(e *entry) (uint64, error) {
		if epoch < e.turn.epoch {
			return 0, ErrStale
		}
		var steps uint64
		if e.inFlight {
			e.inFlight = false
			steps++
		}
		if epoch != 0 {
			e.turn = e.turn.at(epoch)
			e.turn.settled = true
			if e.turn.cancelled {
				return steps, nil
			}
		}
		if result == TurnUnknown || e.turn.cancelUnknown {
			return steps + e.move(Unknown), nil
		}
		return steps + e.move(Idle), nil
	})
}

// StartCancel issues the ticket a Cancel needs before it touches the page. Only
// work that is running is cancelled; a task an earlier Cancel left unknown is
// still running while its turn is in flight. An Agent that owes a result is not
// the page's to cancel: it has its own path.
func (r Registry) StartCancel(id string, epoch uint64) (Ticket, error) {
	ticket, err := r.ticket(id, epoch)
	if err != nil {
		return Ticket{}, err
	}
	task := r.entries[r.find(id)].task
	if task.Agent.pending() {
		return Ticket{}, ErrBusy
	}
	if task.Lifecycle != Running && (task.Lifecycle != Unknown || !ticket.InFlight) {
		return Ticket{}, ErrIdle
	}
	return ticket, nil
}

func (r Registry) ticket(id string, epoch uint64) (Ticket, error) {
	i := r.find(id)
	if i < 0 {
		return Ticket{}, ErrMissing
	}
	e := r.entries[i]
	if epoch < e.turn.epoch {
		return Ticket{}, ErrStale
	}
	ticket := Ticket{TaskID: id, TurnID: e.task.TurnID, Epoch: epoch}
	if epoch != 0 {
		ticket.Settled = e.turn.at(epoch).settled
		ticket.InFlight = !ticket.Settled
	}
	return ticket, nil
}

// FinishCancel writes a Cancel's result, if the route's epoch is still the
// ticket's. ErrStale means the result is not the current turn's: it is reported
// to whoever asked, and nothing is written.
func (r Registry) FinishCancel(ticket Ticket, epoch uint64, result CancelResult) (Registry, error) {
	if result != CancelConfirmed && result != CancelUnknown {
		return r, ErrValue
	}
	return r.change(ticket.TaskID, func(e *entry) (uint64, error) {
		if e.task.TurnID != ticket.TurnID || epoch != ticket.Epoch || epoch < e.turn.epoch || ticket.Settled {
			return 0, ErrStale
		}
		if ticket.InFlight && epoch != 0 {
			e.turn = e.turn.at(epoch)
			switch {
			case result == CancelConfirmed:
				e.turn.cancelled = true
			case e.turn.settled:
				return 0, ErrStale
			default:
				e.turn.cancelUnknown = true
			}
		}
		if result == CancelConfirmed {
			return e.move(Cancelled), nil
		}
		return e.move(Unknown), nil
	})
}

// move sets the lifecycle and reports the revision steps it took.
func (e *entry) move(to Lifecycle) uint64 {
	if e.task.Lifecycle == to {
		return 0
	}
	e.task.Lifecycle = to
	return 1
}
