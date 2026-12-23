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

// halt stops the connector and confirms that it stopped, as the owner's Stop
// does: the lifecycle, then the tunnel, then the session with what it serves. A
// step that fails still closes the session, and then nothing is confirmed. No
// step is repeated.
func (s *Service) halt(ctx context.Context) (capability.SessionClosure, bool) {
	if !s.stopClear(ctx) {
		return capability.SessionClosure{}, false
	}
	// A fresh session never owned the tunnel an earlier run left: only its own
	// session is closed, and the old lifecycle marks stay history.
	if s.deps.Desktop.Fresh() && !s.deps.Tunnel.State().Running {
		closure, err := s.deps.Session.Close(ctx)
		return closure, err == nil
	}
	err := s.deps.Lifecycle.BeginStop(ctx)
	if err == nil {
		err = errors.Join(s.deps.Lifecycle.WaitForStop(ctx), s.deps.Tunnel.Stop())
	}
	closure, closed := s.deps.Session.Close(ctx)
	if errors.Join(err, closed) != nil {
		return closure, false
	}
	return closure, s.deps.Lifecycle.ConfirmStop(ctx) == nil
}
