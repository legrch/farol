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
//
// A Cancel of epoch 0 is of no turn: of work on a task page that has no number
// here. An open turn refuses it, since that turn has its own Cancel, and a turn
// opened since it was issued makes its result stale. It records nothing of a
// turn.

// turn is what this run knows of the task's latest page turn. It is never
// stored.
type turn struct {
	epoch uint64
	// opened: Open took the turn. A Cancel or an end records an epoch too, and
	// that opens nothing.
	opened, settled, cancelled, cancelUnknown bool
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
	// After: for a Cancel of epoch 0, the latest turn's epoch when it was
	// issued.
	After uint64
}

// open says that a turn Open took has not ended.
func (t turn) open() bool { return t.opened && !t.settled }

// A turn is admitted in two transitions, in today's order. Open marks the task
// running before the admission is awaited, so that a turn an update must wait
// for is written before anything can submit it; Launch publishes it in flight
// once the admission succeeded. A Cancel may run between the two. An admission
// that fails after Open is ended by Settle: until then the task stays running,
// whatever its page shows.

// Open takes the epoch of a turn being admitted and marks its task running.
// Whatever is already recorded of that epoch came after the mark, a Cancel
// among it, and stands.
func (r Registry) Open(id string, epoch uint64) (Registry, error) {
	if epoch == 0 {
		return r, ErrValue
	}
	return r.change(id, func(e *entry) (uint64, error) {
		if epoch < e.turn.epoch {
			return 0, ErrStale
		}
		if epoch == e.turn.epoch {
			e.turn.opened = true
			return 0, nil
		}
		e.turn = turn{epoch: epoch, opened: true}
		return e.move(Running), nil
	})
}

// Launch puts the admitted turn of an epoch in flight. Only a turn that Open
// took and that has not ended can be launched, so a flight always has its mark.
// It writes no lifecycle: that was done before the admission, and a Cancel since
// may have written its result.
func (r Registry) Launch(id string, epoch uint64) (Registry, error) {
	if epoch == 0 {
		return r, ErrValue
	}
	return r.change(id, func(e *entry) (uint64, error) {
		if epoch != e.turn.epoch || !e.turn.opened || e.turn.settled {
			return 0, ErrStale
		}
		if e.inFlight {
			return 0, nil
		}
		e.inFlight = true
		return 1, nil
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
	ticket := Ticket{TaskID: id, TurnID: e.task.TurnID, Epoch: epoch}
	if epoch == 0 {
		if e.turn.open() {
			return Ticket{}, ErrStale
		}
		ticket.After = e.turn.epoch
		return ticket, nil
	}
	if epoch < e.turn.epoch {
		return Ticket{}, ErrStale
	}
	ticket.Settled = e.turn.at(epoch).settled
	ticket.InFlight = !ticket.Settled
	return ticket, nil
}

// stale says that the result of this ticket is not the current turn's.
func (e *entry) stale(ticket Ticket, epoch uint64) bool {
	if e.task.TurnID != ticket.TurnID || epoch != ticket.Epoch || ticket.Settled {
		return true
	}
	if epoch == 0 {
		return e.turn.open() || e.turn.epoch != ticket.After
	}
	return epoch < e.turn.epoch
}

// FinishCancel writes a Cancel's result, if the route's epoch is still the
// ticket's. ErrStale means the result is not the current turn's: it is reported
// to whoever asked, and nothing is written.
func (r Registry) FinishCancel(ticket Ticket, epoch uint64, result CancelResult) (Registry, error) {
	if result != CancelConfirmed && result != CancelUnknown {
		return r, ErrValue
	}
	return r.change(ticket.TaskID, func(e *entry) (uint64, error) {
		if e.stale(ticket, epoch) {
			return 0, ErrStale
		}
		if ticket.InFlight {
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
