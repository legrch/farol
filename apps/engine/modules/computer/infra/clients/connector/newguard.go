package connector

import (
	"sync"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

type Guards struct{}

func (Guards) NewGuard() capabilityport.PublicationLock {
	return &sync.Mutex{}
}
