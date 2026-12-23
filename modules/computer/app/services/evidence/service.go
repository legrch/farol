// Package evidence publishes the support report of this computer into a file
// the owner chose. It reads the operations log and the settings from their
// owners and takes from the desktop only what the desktop alone knows. Nothing
// of the report is logged.
package evidence

import (
	"github.com/legrch/farol/modules/computer/app/ports/peer"
	"github.com/legrch/farol/modules/computer/app/ports/repo"
)

// Dependencies are the owners the report is read from and the file it goes to.
type Dependencies struct {
	Log      peer.EvidenceLog
	Settings peer.EvidenceSettings
	Files    repo.Evidence
}

// Service publishes support reports.
type Service struct{ Dependencies }

// New composes the service; it touches nothing until it is called.
func New(d Dependencies) *Service { return &Service{Dependencies: d} }
