package start

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// StopCommand is the ordinary Stop of the connector: the owner's, or Quit's
// or an installed update's where Owner is false. Renewed is the owner's Stop
// asked anew by Farol, whose row says so. Change is asked by the window's folder
// flow as an owner's Stop, whose row and session say the change. The context of
// Stop carries Quit's deadline, which bounds the waiting for the start under way
// and for the members.
// Since, where set, makes it a Stop Farol asks by itself to finish an earlier
// answer with that Begun: it is refused, having done nothing, where a start was
// begun since or anything is under way.
type StopCommand struct {
	Owner, Update, Renewed, Change bool
	Since                          *uint64
}

// StopResult is its answer: done only where the stop is confirmed, refused only
// while the journal reads that an original stop restricts, and nothing was
// withdrawn or sent. The owner's Stop is told where no change is under way that
// would finish it. A journal that cannot be read holds no Stop back.
type StopResult struct {
	Outcome
	// Left: nothing of this process runs, and the one thing not confirmed is the
	// end of a client that an earlier run left.
	Left bool
}

// Stop withdraws what is under way and halts the connector. One asked while
// another runs joins it and answers as it did. No start is admitted until it
// ends. It records nothing of the runtime: that is the caller's to do. The row
// of a Stop the owner joined is the owner's; one that is open already as Farol's
// stays that, and the owner's Stop has a row beside it.
func (s *Service) Stop(ctx context.Context, command StopCommand) (*StopResult, error) {
	kept := context.WithoutCancel(ctx)
	s.mu.lock()
	// Looked at under the lock which admits a start: none comes between.
	if since := command.Since; since != nil {
		var refusal connector.Refusal
		switch {
		case s.running != nil || s.stop != nil:
			refusal = connector.RefusedRunning
		case s.acted > *since:
			refusal = connector.RefusedAuthority
		}
		if refusal != "" {
			s.mu.unlock()
			return &StopResult{Outcome: s.refused(kept, refusal)}, nil
		}
	}
	if other := s.stop; other != nil {
		joins := command.source() == capability.LogOwner && other.source != capability.LogOwner
		beside := joins && other.told
		if joins {
			other.source = capability.LogOwner
		}
		s.mu.unlock()
		end := haltUnconfirmed
		if beside {
			told := s.deps.Log.Begin(kept, capability.ConnectorOperation{Kind: capability.LogStop, Source: capability.LogOwner})
			defer func() { told(kept, stopEnd(end)) }()
		}
		select {
		case <-other.done:
			switch {
			case other.result.Status == Done:
				end = haltConfirmed
			case other.result.Code == client.TunnelEarlierClient:
				end = haltHeld
				// The one that ran may not be the owner's, and his Stop saves the
				// unknown runtime whichever of them halts.
				if command.Owner && !other.result.Left {
					s.doubt(kept)
				}
			}
			return &other.result, nil
		case <-ctx.Done():
			return &StopResult{Outcome: s.answer(kept, Unknown, string(connector.RefusedStopUnconfirmed))}, nil
		}
	}
	mine := &stopping{done: make(chan struct{}), source: command.source(), finishes: command.Since != nil}
	s.stop = mine
	begun := s.begun
	s.mu.unlock()
	mine.result.Outcome = s.answer(kept, Unknown, string(connector.RefusedStopUnconfirmed))
	defer func() {
		s.mu.lock()
		s.stop = nil
		s.mu.unlock()
		close(mine.done)
	}()
	mine.result = s.stopNow(ctx, command, mine)
	mine.result.Begun = begun
	return &mine.result, nil
}

// source is who the operations log says asked for it.
func (c StopCommand) source() string {
	if c.Owner && !c.Renewed && !c.Change && c.Since == nil {
		return capability.LogOwner
	}
	return capability.LogFarol
}

func (c StopCommand) ended() connector.SessionEnd {
	switch {
	case c.Change:
		return connector.EndedByChange
	case c.Owner:
		return connector.EndedByOwner
	case c.Update:
		return connector.EndedByUpdate
	}
	return connector.EndedByQuit
}

// stopping is the ordinary Stop under way. result is read once done is closed.
type stopping struct {
	done   chan struct{}
	result StopResult
	// source is whose the row is and told says that it is open, both under the
	// owner's mu.
	source string
	told   bool
	// finishes says that it finishes the answer of an earlier one.
	finishes bool
}

func (s *Service) stopNow(until context.Context, command StopCommand, mine *stopping) StopResult {
	kept := context.WithoutCancel(until)
	// Looked at before anything: a refused Stop withdraws nothing.
	if code := s.barred(kept, command.Owner); code != "" {
		return StopResult{Outcome: s.refused(kept, code)}
	}
	s.mu.lock()
	s.gaveUp = false
	s.mu.unlock()
	// A check that lasts between its calls locks no Stop out, and none goes on
	// over a connector that was stopped.
	s.deps.Slot.EndChecks()
	// Asked before the withdrawal: what it ends at once was still under way.
	under := s.starting()
	// The cancellation precedes the wait for the turn, so that a repair which
	// has it opens nothing afterwards. Its error is nil by construction.
	_, _ = s.Withdraw(kept, WithdrawCommand{})
	if s.take(until) {
		defer s.turn.unlock()
		asked := order{ordinary: mine, under: under, ended: command.ended()}
		switch _, end := s.ordered(until, asked, new(connector.StartRevision)); end {
		case haltConfirmed:
			return StopResult{Outcome: s.answer(kept, Done, "")}
		case haltLeft:
			return StopResult{Outcome: s.answer(kept, Unknown, string(end.unconfirmed())), Left: true}
		case haltHeld:
			if command.Owner {
				s.doubt(kept)
			}
			return StopResult{Outcome: s.answer(kept, Unknown, string(end.unconfirmed()))}
		case haltUntouched:
			// A start under way was withdrawn: something did happen.
			if !under {
				return StopResult{Outcome: s.refused(kept, connector.RefusedStopUnconfirmed)}
			}
		}
	}
	return StopResult{Outcome: s.answer(kept, Unknown, string(connector.RefusedStopUnconfirmed))}
}

// barred is why an original stop refuses this Stop, empty where none does.
func (s *Service) barred(ctx context.Context, owner bool) connector.Refusal {
	if !s.restricting(ctx) {
		return ""
	}
	if !owner || s.deps.Reservation.Held(ctx) {
		return connector.RefusedStopUnconfirmed
	}
	// No change is under way now. One may have ended between the two looks, so
	// the journal is read again.
	if s.restricting(ctx) {
		return codeStopUnfinished
	}
	return ""
}

// restricting reports an original stop that the journal reads as pending, which
// refuses the ordinary halt. One that cannot be read does not: nobody can finish
// what is pending in it, and stopping only takes away.
func (s *Service) restricting(ctx context.Context) bool {
	ledger, err := s.deps.Stops.Status(ctx)
	return err == nil && ledger.Pending()
}

// doubt saves a runtime that still reads as running as one of unknown outcome,
// after a halt that only an earlier client keeps from being confirmed. Nothing
// gives such a runtime back, and a Stop that finds the client gone settles it.
// A write that fails leaves it as it was.
func (s *Service) doubt(ctx context.Context) {
	held, _, shown := s.held(ctx)
	runtime := held.Connector.Runtime
	if !shown || runtime == nil || runtime.State == connector.RuntimeUnknown {
		return
	}
	s.deps.Records.Runtime(ctx, connector.RuntimeObservation{
		State: connector.RuntimeUnknown, RuntimeGeneration: runtime.RuntimeGeneration,
		ComputerGeneration: held.Computer.Generation, BuildID: s.deps.BuildID,
	}, s.deps.Now())
}

// HaltCommand stops the running connector for a change of the authority. With
// Parent and Admit it is an original stop: Admit records it. It is asked with
// the turn of the halt taken, so that no other halt runs between the record and
// the close; false asks nothing more. With neither it is the ordinary halt,
// which an original stop restricts. The caller holds the reservation and the
// slot.
type HaltCommand struct {
	Parent string
	Admit  func(context.Context) bool
}

// HaltResult is its answer. Revision is that of the Stop this halt began, which
// the confirmation it asks for must carry.
type HaltResult struct {
	Confirmed bool
	Revision  connector.StartRevision
	Closure   connector.Closure
}

// Halt runs that halt. Once begun it runs to its end.
func (s *Service) Halt(ctx context.Context, command HaltCommand) (*HaltResult, error) {
	kept := context.WithoutCancel(ctx)
	result := &HaltResult{}
	if (command.Parent == "") != (command.Admit == nil) || !s.deps.Slot.Claimed() || !s.deps.Reservation.Stands(kept) {
		return result, nil
	}
	s.turn.lock()
	defer s.turn.unlock()
	closure, end := s.ordered(kept, order{ended: connector.EndedByChange, parent: command.Parent, admit: command.Admit}, &result.Revision)
	result.Closure, result.Confirmed = closure, end == haltConfirmed
	return result, nil
}

// StopIdleCommand raises and confirms the lifecycle's Stop for a change of the
// authority which finds no tunnel running. The caller holds the reservation.
type StopIdleCommand struct{}

// StopIdleResult is its answer. Asked is false where nothing was asked: without
// the reservation, over an original stop or beside a tunnel that runs.
type StopIdleResult struct{ Asked, Confirmed bool }

// StopIdle takes the turn of a halt, so that no other stop begins between its
// Stop and the confirmation. Once begun it runs to its end.
func (s *Service) StopIdle(ctx context.Context, _ StopIdleCommand) (*StopIdleResult, error) {
	kept := context.WithoutCancel(ctx)
	result := &StopIdleResult{}
	if !s.deps.Reservation.Stands(kept) {
		return result, nil
	}
	s.turn.lock()
	defer s.turn.unlock()
	if !s.stopClear(kept) || s.deps.Tunnel.State().Running {
		return result, nil
	}
	result.Asked = true
	revision, err := s.deps.Lifecycle.BeginStop(kept)
	result.Confirmed = err == nil && s.deps.Lifecycle.ConfirmStop(kept, revision) == nil
	// It ends no session and no tunnel, so it never clears what a halt left.
	if !result.Confirmed {
		s.prove(false)
	}
	return result, nil
}

// The one ordered halt of the connector. A repair, a recovery, a drain, an
// original stop, the owner's Stop and Quit all run it, one at a time: begin the
// lifecycle's Stop, for the Stop itself wait for the start under way, wait for
// the members, stop the tunnel, close the session, and
// confirm under the revision of this Stop. A step that fails ends the
// confirmation, not the halt: the tunnel is stopped and the session closed
// whatever the lifecycle said. No step is repeated; an owner whose stop or
// close ended unknown sends nothing again.

// restricts is restricting, or for a drain of Farol's own all but stopClear.
func (s *Service) restricts(ctx context.Context, own bool) bool {
	if own {
		return !s.stopClear(ctx)
	}
	return s.restricting(ctx)
}

// stopClear reports that no original stop restricts the authority. One that
// cannot be read does: it admits no work of Farol's own and no idle Stop for a
// change which gives access.
func (s *Service) stopClear(ctx context.Context) bool {
	ledger, err := s.deps.Stops.Status(ctx)
	return err == nil && !ledger.Pending()
}

// confirmed reports that no Stop awaits its confirmation: none of this process,
// and none the lifecycle marks. One that cannot be read does.
func (s *Service) confirmed(ctx context.Context) bool {
	s.mu.lock()
	unproven := s.unproven
	s.mu.unlock()
	if unproven {
		return false
	}
	pending, err := s.deps.Lifecycle.HasUnconfirmedStop(ctx)
	return err == nil && !pending
}

// prove records whether the whole halt just run was confirmed.
func (s *Service) prove(confirmed bool) {
	s.mu.lock()
	defer s.mu.unlock()
	s.unproven = !confirmed
}

// halting is what became of one halt.
type halting uint8

const (
	// haltUntouched: nothing was asked of the lifecycle, the tunnel or the
	// session.
	haltUntouched halting = iota + 1
	// haltUnconfirmed: something was asked and the stop is not confirmed.
	haltUnconfirmed
	// haltLeft: nothing of this process runs, but a client that an earlier run
	// left holds its lock. It binds no start: each takes that lock before it
	// spawns.
	haltLeft
	haltConfirmed
	// haltYielded: another halt has the turn and this caller was withdrawn
	// while it waited. Nothing was asked.
	haltYielded
	// haltHeld: the same of a lifetime that ran a connector or a start itself:
	// everything was asked, and only the lock of an earlier client keeps the stop
	// from being confirmed. It has to be confirmed before a start.
	haltHeld
)

// refusedEarlierClient is the tunnel owner's code as an answer spells it.
const refusedEarlierClient = connector.Refusal(client.TunnelEarlierClient)

// unconfirmed is the code of a halt that asked something and was not confirmed.
func (h halting) unconfirmed() connector.Refusal {
	if h == haltHeld || h == haltLeft {
		return refusedEarlierClient
	}
	return connector.RefusedStopUnconfirmed
}

// earlierClient says that err is the tunnel owner's word for a client it does
// not own, which holds the lock.
func earlierClient(err error) bool { return err != nil && code(err) == client.TunnelEarlierClient }

// ended is what a halt which asked something came to.
func ended(stopped bool) halting {
	if stopped {
		return haltConfirmed
	}
	return haltUnconfirmed
}

// order is what one halt is asked for. With nothing but ended it is the halt of
// a caller which holds the reservation and the slot.
type order struct {
	// ordinary is the Stop itself, which withdraws and waits for the start under
	// way; under says there was one when it was asked.
	ordinary *stopping
	under    bool
	// own marks a drain for work of Farol's own, which owes the connection back
	// and so needs a journal that reads.
	own bool
	// ended is why the session is closed.
	ended connector.SessionEnd
	// source marks another halt with a row of its own in the operations log and
	// says who asked: a drain's, and as Farol's own a recovery's.
	source string
	// parent is the original stop it runs under, and admit records that stop;
	// false asks nothing.
	parent string
	admit  func(context.Context) bool
}

// stopEnd is a stop's end as the operations log says it. One that is not
// confirmed is never told as one of a known end.
func stopEnd(end halting) capability.ConnectorEnd {
	if end == haltConfirmed {
		return capability.ConnectorEnd{}
	}
	return capability.ConnectorEnd{Code: string(end.unconfirmed()), Lost: true}
}

// take gets the one turn of a halt, waiting for another's until ctx ends. A free
// turn is taken whatever became of ctx.
func (s *Service) take(ctx context.Context) bool {
	select {
	case s.turn <- struct{}{}:
		return true
	default:
	}
	select {
	case s.turn <- struct{}{}:
		return true
	case <-ctx.Done():
		return false
	}
}

// halt is the halt of a caller which holds the reservation and the slot, part of
// that caller's work and without a row of its own. Ending ctx ends its waiting
// for another halt, never a halt it began. The revision of its Stop is left in
// seen: what follows is ordered against it.
func (s *Service) halt(ctx context.Context, ended connector.SessionEnd, seen *connector.StartRevision) (connector.Closure, halting) {
	return s.turned(ctx, order{ended: ended}, seen)
}

// turned runs the halt once it has the turn.
func (s *Service) turned(ctx context.Context, asked order, seen *connector.StartRevision) (connector.Closure, halting) {
	if !s.take(ctx) {
		return connector.Closure{}, haltYielded
	}
	defer s.turn.unlock()
	return s.ordered(context.WithoutCancel(ctx), asked, seen)
}

// settle withdraws what is under way and waits for its end until ctx ends.
func (s *Service) settle(ctx context.Context) error {
	withdrawn, err := s.Withdraw(ctx, WithdrawCommand{})
	if err != nil {
		return err
	}
	select {
	case <-withdrawn.Settled:
		return nil
	default:
	}
	select {
	case <-withdrawn.Settled:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// lockFree requires a known host before probing its client lock. Without
// that evidence the session must retain the endpoint.
func (s *Service) lockFree() bool {
	if s.deps.Root == nil || s.deps.Held == nil {
		return false
	}
	root, known := s.deps.Root()
	return known && !s.deps.Held(root)
}

// ordered runs the halt; the caller has the turn. until bounds the waiting for
// the start and the members, and a halt whose until ended before the
// confirmation is not confirmed. Everything else gets a context nothing ends
// and is waited for within its owner's bound.
func (s *Service) ordered(until context.Context, asked order, seen *connector.StartRevision) (closure connector.Closure, end halting) {
	kept := context.WithoutCancel(until)
	// The original stop restricts every halt but its own.
	if asked.parent == "" && s.restricts(kept, asked.own) || asked.admit != nil && !asked.admit(kept) {
		return connector.Closure{}, haltUntouched
	}
	// Whatever this halt comes to is the end of the starts that await one.
	defer func() { s.endLeft(end) }()
	session := capability.CloseOrder{Ended: asked.ended, OriginalStopParent: asked.parent}
	// A fresh session never owned the tunnel an earlier run left: only its own
	// session is closed, and the old lifecycle marks stay history. A Stop of this
	// lifetime that nobody confirmed still has to be. An admitted original stop
	// takes the whole way: the journal waits for its close. A client that run left
	// may live, so the Stop itself asks the tunnel's owner all the same; what
	// follows another halt is a start, which takes the client's lock first.
	if asked.parent == "" && s.deps.Desktop.Fresh() && !asked.under && !s.deps.Tunnel.State().Running && s.confirmed(kept) {
		var left error
		if asked.ordinary != nil {
			left = s.deps.Tunnel.Stop()
			session.ClientGone = left == nil
		} else {
			// The client's lock says whether the endpoint's files still have a
			// reader, and the halt's own end does not hang on the answer.
			session.ClientGone = !s.deps.Tunnel.State().Unresolved && s.lockFree()
		}
		closure, err := s.deps.Session.Close(kept, session)
		came := ended(errors.Join(left, err) == nil)
		if left != nil {
			came = haltUnconfirmed
			if err == nil && earlierClient(left) {
				came = haltHeld
				if !s.unresolved() {
					came = haltLeft
				}
			}
			if came != haltLeft {
				s.prove(false)
			}
		}
		// A client that was left makes this a stop with a row of its own, and
		// the one that finishes it, once the client is gone, tells its end.
		if left != nil || asked.ordinary != nil && asked.ordinary.finishes {
			s.haltRow(kept, asked)(came)
		}
		return closure, came
	}
	// Opened only here, past every look that may refuse: a halt that asked
	// nothing leaves no row, however often it is tried.
	told := s.haltRow(kept, asked)
	defer func() { told(end) }()
	// Publishing the durable Stop can end the tunnel before Stop is asked: its
	// owner is told first, and told again where the stop failed.
	s.deps.Tunnel.Closing(true)
	revision, err := s.deps.Lifecycle.BeginStop(kept)
	begun := err == nil
	if begun {
		*seen = revision
	}
	if asked.ordinary != nil {
		err = errors.Join(err, s.settle(until))
	}
	if err == nil {
		err = s.deps.Lifecycle.WaitForStop(until)
	}
	stopped := s.deps.Tunnel.Stop()
	session.ClientGone = err == nil && stopped == nil
	closure, closed := s.deps.Session.Close(kept, session)
	if errors.Join(err, stopped, closed, until.Err()) != nil || s.deps.Lifecycle.ConfirmStop(kept, revision) != nil {
		s.deps.Tunnel.Closing(false)
		s.prove(false)
		if earlierClient(stopped) && errors.Join(err, closed) == nil {
			return closure, haltHeld
		}
		return closure, haltUnconfirmed
	}
	s.prove(true)
	return closure, haltConfirmed
}
