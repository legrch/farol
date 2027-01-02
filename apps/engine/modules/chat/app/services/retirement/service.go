// Package retirement is the one retirement of a backend generation: at most one
// prepare, and the ACK of exactly what that prepare published. It publishes
// through the handoff owner and judges no journal or store state itself.
package retirement

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
)

// Deps are one backend's handoff owner and the parts of its lifetime.
type Deps struct {
	Gate    owner.Gate
	Owner   capabilityport.HandoffPublisher
	Binding handoff.Binding
	// Freeze joins and freezes every owner of the lifetime in its order and
	// returns the clean retirement of the retiring one.
	Freeze func(context.Context) (repoport.CleanRetirement, error)
	// Release joins the original reader; an unknown close forbids an ACK.
	Release func() error
}

// Service holds the one claim and its publication, read and written under the
// gate only. New gives the only pointer to it; composition builds it once.
type Service struct {
	deps        Deps
	attempted   bool
	publication *handoff.Publication
}

func New(deps Deps) *Service {
	return &Service{deps: deps}
}
