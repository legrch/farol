// Package guide follows one explicit folder approval. A run belongs to the
// engine, so losing a window cannot interrupt or repeat a dispatched step.
package guide

import (
	"github.com/legrch/farol/apps/engine/kernel/app/pkg/gate"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/access"
)

type Deps struct {
	Settings   capabilityport.SettingsRecord
	Authority  capabilityport.GuideAuthority
	Folder     capabilityport.GuideFolder
	Connection capabilityport.GuideConnection
	Resume     capabilityport.GuideResume
	BuildID    string
	IDs        clientport.FreshIDs
}

type run struct {
	answer   access.Answer
	stops    uint64
	lostStop *uint64
	done     chan struct{}
}

// The gate protects admission and publication only. No owner is called under it.
type Service struct {
	deps      Deps
	mu        gate.Lock
	closed    bool
	active    *run
	results   map[string]*run
	uncertain *uint64
}

func New(deps Deps) *Service {
	return &Service{
		deps:    deps,
		mu:      gate.New(),
		results: make(map[string]*run),
	}
}
