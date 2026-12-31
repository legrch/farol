// Package root is one Computer root as its owners share it. It keeps nothing on
// disk: the access Store it holds does.
package root

import (
	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
)

// gate is one lock of a root that its owners share.
type gate interface {
	Lock()
	TryLock() bool
	Unlock()
}

// Root is one Computer root as its owners share it: its four locks, what it
// holds at the moment they ask, and the claim of one operation ID.
type Root struct {
	Effects, Fence, State gate
	Projection            interface {
		gate
		RLock()
		RUnlock()
	}
	Store     func() access.Held
	Native    func() store.Files
	Clock     func() port.Clock
	Approvals func() peer.IntentClock
	Identity  func() authority.PublicationIdentity
	Claim     func(operation string) error
}
