package access

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// rootLock is one lock of a root that its owners share.
type rootLock interface {
	Lock()
	TryLock() bool
	Unlock()
}

// Root is one Computer root as its owners share it: its four locks, what it
// holds at the moment they ask, and the claim of one operation ID.
type Root struct {
	Effects, Fence, State rootLock
	Projection            interface {
		rootLock
		RLock()
		RUnlock()
	}
	Store     func() Held
	Native    func() client.Files
	Clock     func() port.Clock
	Approvals func() peer.IntentClock
	Identity  func() authority.PublicationIdentity
	Claim     func(operation string) error
}

// SessionStatus reads the current store at call time.
func (held Root) SessionStatus(ctx context.Context) (uint64, bool, error) {
	status, err := held.Store().Status(ctx)
	return status.Generation, status.ApprovalPresent, err
}
