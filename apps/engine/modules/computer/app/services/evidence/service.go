// Package evidence publishes the support report of this computer into a file
// the owner chose. It reads the operations log and the settings from their
// owners and takes from the desktop only what the desktop alone knows. Nothing
// of the report is logged.
package evidence

import (
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
)

// Dependencies are the owners the report is read from and the file it goes to.
type Dependencies struct {
	Log      capability.RetainedLog
	Settings peer.EvidenceSettings
	Files    repo.Evidence
	Timers   client.Timers
}

// Service publishes support reports.
type Service struct {
	Dependencies
	// writing holds one place for each publication under way.
	writing chan struct{}
}

// New composes the service; it touches nothing until it is called.
func New(d Dependencies) *Service {
	return &Service{Dependencies: d, writing: make(chan struct{}, stalledLimit)}
}
