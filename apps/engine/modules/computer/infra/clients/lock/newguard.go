package lock

import (
	"sync"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// NewGuard returns a fresh guard that serializes one publication.
func (Client) NewGuard() capabilityport.PublicationLock {
	return &sync.Mutex{}
}
