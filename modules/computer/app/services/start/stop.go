package start

import (
	"context"
	"errors"

	"github.com/legrch/farol/modules/computer/app/ports/capability"
)

// stopClear reports that no original stop restricts the authority. One that
// cannot be read does.
func (s *Service) stopClear(ctx context.Context) bool {
	ledger, err := s.deps.Stops.Status(ctx)
	return err == nil && !ledger.Pending()
}

// confirmed reports that no Stop of the lifecycle awaits its confirmation. One
// that cannot be read does.
func (s *Service) confirmed(ctx context.Context) bool {
	pending, err := s.deps.Lifecycle.HasUnconfirmedStop(ctx)
	return err == nil && !pending
}

// halting is what became of one halt.
type halting uint8

const (
	// haltUntouched: an original stop restricts it, or could not be ruled out,
	// and nothing was asked of the lifecycle, the tunnel or the session.
	haltUntouched halting = iota + 1
	// haltUnconfirmed: something was asked and the stop is not confirmed.
	haltUnconfirmed
	haltConfirmed
)

// ended is what a halt which asked something came to.
func ended(stopped bool) halting {
	if stopped {
		return haltConfirmed
	}
	return haltUnconfirmed
}

// halt stops the connector and confirms that it stopped, as the owner's Stop
// does: the lifecycle, then the tunnel, then the session with what it serves. A
// step that fails still closes the session, and then nothing is confirmed. No
// step is repeated. The revision of its Stop is left in seen: what follows is
// ordered against it.
func (s *Service) halt(ctx context.Context, seen *capability.StartRevision) (capability.SessionClosure, halting) {
	if !s.stopClear(ctx) {
		return capability.SessionClosure{}, haltUntouched
	}
	// A fresh session never owned the tunnel an earlier run left: only its own
	// session is closed, and the old lifecycle marks stay history. A Stop of this
	// lifetime that nobody confirmed still has to be.
	if s.deps.Desktop.Fresh() && !s.deps.Tunnel.State().Running && s.confirmed(ctx) {
		closure, err := s.deps.Session.Close(ctx)
		return closure, ended(err == nil)
	}
	// Publishing the durable Stop can end the tunnel before Stop is asked: its
	// owner is told first, and told again where the stop failed.
	s.deps.Tunnel.Closing(true)
	revision, err := s.deps.Lifecycle.BeginStop(ctx)
	if err == nil {
		*seen = revision
		err = s.deps.Lifecycle.WaitForStop(ctx)
	}
	// A Stop that could not be asked still ends the tunnel this run owns; nothing
	// is confirmed by it.
	err = errors.Join(err, s.deps.Tunnel.Stop())
	closure, closed := s.deps.Session.Close(ctx)
	if errors.Join(err, closed) != nil || s.deps.Lifecycle.ConfirmStop(ctx, revision) != nil {
		s.deps.Tunnel.Closing(false)
		return closure, haltUnconfirmed
	}
	return closure, haltConfirmed
}
