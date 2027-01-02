package settings

import (
	"github.com/legrch/farol/apps/engine/kernel/app/pkg/gate"
	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
)

// leases are the holds of admitted edits, by operation. It calls none of them,
// and its gate is held over the map alone.
type leases struct {
	guard gate.Lock
	held  map[string]peerport.DocumentLease
}

func newLeases() leases {
	return leases{
		guard: gate.New(),
		held:  map[string]peerport.DocumentLease{},
	}
}

func (l leases) keep(operation string, lease peerport.DocumentLease) {
	l.guard.Lock()
	defer l.guard.Unlock()
	l.held[operation] = lease
}

// take removes the hold of an operation and answers it, nil where none is held.
func (l leases) take(operation string) peerport.DocumentLease {
	l.guard.Lock()
	defer l.guard.Unlock()
	lease := l.held[operation]
	delete(l.held, operation)
	return lease
}
