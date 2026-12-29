package execution

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// AdmitQuery asks for one lease of the capability its operation needs.
type AdmitQuery struct{ Kind authority.Capability }

// AdmitResult is the operation's private lease.
type AdmitResult struct{ Lease *Lease }

// Admit observes current owners once, then returns a private immutable lease.
// It does not change the durable participant, admit an identity, clear intent,
// dispatch work or replay any operation. The owning parsed operation selects the
// budget: root-scoped Shell has 10m, composite verification 120s, other work 15s.
func (s *Service) Admit(ctx context.Context, query AdmitQuery) (*AdmitResult, error) {
	lease, err := s.admit(ctx, query.Kind, false)
	if err != nil {
		return nil, err
	}
	return &AdmitResult{Lease: lease}, nil
}
