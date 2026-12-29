package authority

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/admission"
)

// ReserveCommand asks for the authority for the connector key change that its
// own owner makes.
type ReserveCommand struct{}

// ReserveResult carries the release of a granted reservation; Release is nil
// where it was refused.
type ReserveResult struct {
	Outcome
	Release func()
	Held
}

// Reserve takes the reservation and the connector's slot for a change of the
// connector key. An unfinished original stop refuses it, and so does a desktop
// that quits or that an installed update holds.
func (s *Service) Reserve(ctx context.Context, _ ReserveCommand) (*ReserveResult, error) {
	return s.reserve(context.WithoutCancel(ctx)), nil
}

func (s *Service) reserve(ctx context.Context) *ReserveResult {
	release, held := s.try(AuthorityChange, admission.Configure)
	if release == nil {
		return &ReserveResult{Outcome: s.refused(ctx, codeTransition), Held: held}
	}
	// Until the reservation is granted, every way out gives it back, a panic of
	// a port included.
	granted := false
	defer func() {
		if !granted {
			release()
		}
	}()
	if s.deps.Desktop.Closed() {
		return &ReserveResult{Outcome: s.refused(ctx, codeTransition)}
	}
	free, claimed := s.deps.Connector.Claim()
	if !claimed {
		return &ReserveResult{Outcome: s.refused(ctx, codeRunning)}
	}
	defer func() {
		if !granted {
			free()
		}
	}()
	switch ledger, err := s.deps.Stops.Status(ctx); {
	case ledger.Pending():
		// The reservation is held here, so no change is under way that would
		// finish it. Also where the journal cannot be read, by what it last knew.
		return &ReserveResult{Outcome: s.refused(ctx, codeStopUnfinished)}
	case err != nil:
		return &ReserveResult{Outcome: s.refused(ctx, codeTransition)}
	}
	both := func() {
		defer release()
		free()
	}
	reserved := &ReserveResult{Outcome: s.answer(ctx, Done, ""), Release: both}
	granted = true
	return reserved
}
