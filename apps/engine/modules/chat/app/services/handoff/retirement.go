package handoff

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	domainhandoff "github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	domainowner "github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
)

// RetirementDependencies are one backend's handoff owner and the parts of its
// lifetime.
type RetirementDependencies struct {
	Gate    domainowner.Gate
	Owner   capability.HandoffPublisher
	Binding domainhandoff.Binding
	// Freeze joins and freezes every owner of the lifetime in its order and
	// returns the clean retirement of the retiring one.
	Freeze func(context.Context) (repo.CleanRetirement, error)
	// Release joins the original reader; an unknown close forbids an ACK.
	Release func() error
}

// Retirement is the one retirement of a backend generation: at most one
// prepare, and the ACK of exactly what that prepare published. It publishes
// through the handoff owner and judges no journal or store state itself.
type Retirement struct {
	deps RetirementDependencies
	*retirementAttempt
}

// retirementAttempt is the one claim and its publication, read and written
// under the gate only. Every copy of a Retirement shares it, so a copy is never
// a second attempt; composition builds the original once.
type retirementAttempt struct {
	attempted   bool
	publication *domainhandoff.Publication
}

func NewRetirement(deps RetirementDependencies) *Retirement {
	return &Retirement{deps: deps, retirementAttempt: &retirementAttempt{}}
}
