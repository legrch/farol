package publication

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// IdentityQuery asks whom the root's publications belong to.
type IdentityQuery struct{}

// IdentityResult is the root's profile, backend generation, owner and
// computer.
type IdentityResult struct {
	Identity authority.PublicationIdentity
}

// Identity reads the identity this root was built for, from the root each time.
// It takes no gate: the identity is fixed for the root's life.
func (s *Service) Identity(_ context.Context, _ IdentityQuery) (*IdentityResult, error) {
	return &IdentityResult{Identity: s.identity()}, nil
}
