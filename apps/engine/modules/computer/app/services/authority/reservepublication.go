package authority

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/admission"
)

// ReservePublicationCommand asks for the authority for a publication of the
// approval as it stands: its own owner makes it, and it changes no setting.
type ReservePublicationCommand struct{}

// ReservePublicationResult carries the release of a granted reservation; Release
// is nil where it was refused.
type ReservePublicationResult struct {
	Outcome
	Release func()
}

// ReservePublication takes the reservation for it. A connector's core serves only
// the publication it began with, so while one starts or runs the publication is
// refused, before anything is withdrawn. Neither a closed desktop nor an
// unfinished original stop is asked about: a new host publishes before the
// desktop said what it knows, and the settings owner answers for the stop.
func (s *Service) ReservePublication(ctx context.Context, _ ReservePublicationCommand) (*ReservePublicationResult, error) {
	ctx = context.WithoutCancel(ctx)
	release, held := s.try(AuthorityChange, "")
	// Until the reservation is granted, every way out gives it back, a panic of
	// a port included.
	granted := false
	defer func() {
		if release != nil && !granted {
			release()
		}
	}()
	switch {
	// Asked under the reservation, where no start can begin any more. A start that
	// saves a key first runs under the reservation of that change.
	case held.HeldBy == ConnectorStart || s.deps.Connector.Starting() || s.deps.Connector.Running():
		return &ReservePublicationResult{Outcome: s.refused(ctx, admission.ConnectorStop)}, nil
	case release == nil:
		return &ReservePublicationResult{Outcome: s.refused(ctx, codeTransition)}, nil
	}
	reserved := &ReservePublicationResult{Outcome: s.answer(ctx, Done, ""), Release: func() { release() }}
	granted = true
	return reserved, nil
}
