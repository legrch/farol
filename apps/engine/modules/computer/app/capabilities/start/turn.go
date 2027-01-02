package start

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// The one ordered halt of the connector. A repair, a recovery, a drain, an
// original stop, the owner's Stop and Quit all run it, one at a time: begin the
// lifecycle's Stop, for the Stop itself wait for the start under way, wait for
// the members, stop the tunnel, close the session, and
// confirm under the revision of this Stop. A step that fails ends the
// confirmation, not the halt: the tunnel is stopped and the session closed
// whatever the lifecycle said. No step is repeated; an owner whose stop or
// close ended unknown sends nothing again.

// restricts is restricting, or for a drain of Farol's own all but stopClear.
func (s *Capability) restricts(ctx context.Context, own bool) bool {
	if own {
		return !s.stopClear(ctx)
	}
	return s.restricting(ctx)
}

// restricting reports an original stop that the journal reads as pending, which
// refuses the ordinary halt. One that cannot be read does not: nobody can finish
// what is pending in it, and stopping only takes away.
func (s *Capability) restricting(ctx context.Context) bool {
	ledger, err := s.deps.Stops.Status(ctx)
	return err == nil && ledger.Pending()
}

// stopClear reports that no original stop restricts the authority. One that
// cannot be read does: it admits no work of Farol's own and no idle Stop for a
// change which gives access.
func (s *Capability) stopClear(ctx context.Context) bool {
	ledger, err := s.deps.Stops.Status(ctx)
	return err == nil && !ledger.Pending()
}

// confirmed reports that no Stop awaits its confirmation: none of this process,
// and none the lifecycle marks. One that cannot be read does.
func (s *Capability) confirmed(ctx context.Context) bool {
	s.mu.Lock()
	unproven := s.unproven
	s.mu.Unlock()
	if unproven {
		return false
	}
	pending, err := s.deps.Lifecycle.HasUnconfirmedStop(ctx)
	return err == nil && !pending
}

// prove records whether the whole halt just run was confirmed.
func (s *Capability) prove(confirmed bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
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
const refusedEarlierClient = domain.ConnectorRefusal(clientport.TunnelEarlierClient)

// unconfirmed is the code of a halt that asked something and was not confirmed.
func (h halting) unconfirmed() domain.ConnectorRefusal {
	if h == haltHeld || h == haltLeft {
		return refusedEarlierClient
	}
	return domain.ErrConnectorStopUnconfirmed
}

// earlierClient says that err is the tunnel owner's word for a client it does
// not own, which holds the lock.
func earlierClient(err error) bool {
	return err != nil && code(err) == clientport.TunnelEarlierClient
}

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
func stopEnd(end halting) connectorEnd {
	if end == haltConfirmed {
		return connectorEnd{}
	}
	return connectorEnd{
		code: string(end.unconfirmed()),
		lost: true,
	}
}

// take gets the one turn of a halt, waiting for another's until ctx ends. A free
// turn is taken whatever became of ctx.
func (s *Capability) take(ctx context.Context) bool {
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
func (s *Capability) halt(ctx context.Context, ended connector.SessionEnd, seen *connector.StartRevision) (connector.Closure, halting) {
	return s.turned(ctx, order{ended: ended}, seen)
}

// turned runs the halt once it has the turn.
func (s *Capability) turned(ctx context.Context, asked order, seen *connector.StartRevision) (connector.Closure, halting) {
	if !s.take(ctx) {
		return connector.Closure{}, haltYielded
	}
	defer s.turn.Unlock()
	return s.ordered(context.WithoutCancel(ctx), asked, seen)
}

// settle withdraws what is under way and waits for its end until ctx ends.
func (s *Capability) settle(ctx context.Context) error {
	settled := s.withdraw()
	select {
	case <-settled:
		return nil
	default:
	}
	select {
	case <-settled:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// withdraw cancels what is under way: a start, a recovery or the record of an
// unknown transport. It sends nothing itself: whoever withdraws stops the
// connector afterwards, and until then a tunnel still running refuses a plain
// start. The channel closes once nothing is under way.
func (s *Capability) withdraw() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running == nil {
		settled := make(chan struct{})
		close(settled)
		return settled
	}
	s.running.cancel()
	return s.running.done
}

// lockFree requires a known host before probing its client lock. Without
// that evidence the session must retain the endpoint.
func (s *Capability) lockFree() bool {
	if s.deps.Root == nil || s.deps.Lock == nil {
		return false
	}
	root := s.deps.Root.Root()
	return root.Known && !s.deps.Lock.Held(root.Directory)
}

// ordered runs the halt; the caller has the turn. until bounds the waiting for
// the start and the members, and a halt whose until ended before the
// confirmation is not confirmed. Everything else gets a context nothing ends
// and is waited for within its owner's bound.
func (s *Capability) ordered(until context.Context, asked order, seen *connector.StartRevision) (closure connector.Closure, end halting) {
	kept := context.WithoutCancel(until)
	// The original stop restricts every halt but its own.
	if asked.parent == "" && s.restricts(kept, asked.own) || asked.admit != nil && !asked.admit(kept) {
		return connector.Closure{}, haltUntouched
	}
	// Whatever this halt comes to is the end of the starts that await one.
	defer func() { s.endLeft(end) }()
	session := capabilityport.CloseOrder{
		Ended:              asked.ended,
		OriginalStopParent: asked.parent,
	}
	// A fresh session never owned the tunnel an earlier run left: only its own
	// session is closed, and the old lifecycle marks stay history. A Stop of this
	// lifetime that nobody confirmed still has to be. An admitted original stop
	// takes the whole way: the journal waits for its close. A client that run left
	// may live, so the Stop itself asks the tunnel's owner all the same; what
	// follows another halt is a start, which takes the client's lock first.
	if asked.parent == "" && s.deps.Desktop.Facts().Fresh && !asked.under && !s.deps.Tunnel.State().Running && s.confirmed(kept) {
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
