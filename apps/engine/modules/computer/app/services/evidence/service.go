// Package evidence publishes the support report of this computer into a file
// the owner chose. It reads the operations log and the settings from their
// owners and takes from the desktop only what the desktop alone knows. Nothing
// of the report is logged.
package evidence

import (
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
)

// Deps are the owners the report is read from and the file it goes to.
type Deps struct {
	Log      capabilityport.RetainedLog
	Settings peerport.EvidenceSettings
	Files    repoport.Evidence
	Timers   clientport.Timers
}

// Service publishes support reports.
type Service struct {
	Deps
	// writing holds one place for each publication under way.
	writing chan struct{}
}

// New composes the service; it touches nothing until it is called.
func New(d Deps) *Service {
	return &Service{
		Deps:    d,
		writing: make(chan struct{}, stalledLimit),
	}
}
