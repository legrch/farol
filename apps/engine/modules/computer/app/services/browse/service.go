// Package browse owns the owner Settings workspace browsing queries: bounded
// listing, search and metadata snapshots under current owner approval.
package browse

import (
	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
)

type Service struct {
	current capability.CurrentOwnerApproval
	native  store.Folders
	clock   port.Clock
}

// Composition supplies concrete nonnil dependencies. CurrentOwnerApproval owns
// synchronization; its callback is synchronous and cannot escape to another goroutine.
func New(current capability.CurrentOwnerApproval, native store.Folders, clock port.Clock) *Service {
	return &Service{current: current, native: native, clock: clock}
}
