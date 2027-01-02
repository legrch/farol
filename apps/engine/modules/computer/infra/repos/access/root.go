package access

import (
	"context"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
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
	Effects    rootLock
	Fence      rootLock
	State      rootLock
	Projection interface {
		rootLock
		RLock()
		RUnlock()
	}
	Store     func() Held
	Native    func() clientport.Files
	Clock     func() clock.Clock
	Approvals func() peerport.IntentClock
	Identity  func() authority.PublicationIdentity
	Claim     func(operation string) error
}

// SessionStatus reads the current store at call time.
func (held Root) SessionStatus(ctx context.Context) (uint64, bool, error) {
	status, err := held.Store().Status(ctx)
	return status.Generation, status.ApprovalPresent, err
}

func (held Root) CurrentClock() clock.Clock {
	return held.Clock()
}
func (held Root) NativeFolders() clientport.Folders {
	return held.Native()
}
func (held Root) HasNative() bool {
	return held.Native() != nil
}
func (held Root) IntentClock() peerport.IntentClock {
	return held.Approvals()
}
func (held Root) PublicationIdentity() authority.PublicationIdentity {
	return held.Identity()
}
func (held Root) Consume(operation string) error {
	return held.Claim(operation)
}
func (held Root) Access() repoport.AccessRepository {
	return held.Store()
}
func (held Root) Files() clientport.Files {
	return held.Native()
}
