// Package document serves the approval of the saved settings for their one
// writer: a second, small owner beside the publication of the root, with its own
// gate and the last served publication.
package document

import (
	"time"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/gate"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/proof"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// Deps are what the publications of the settings document need beside
// their root. Gate is a lock of their own. Tasks derives what a publication
// carries for the owner of the tasks, and Published is told of each
// acknowledged one.
type Deps struct {
	Root capabilityport.DocumentPublication
	// Gate is the lock of the served publication, under which nothing is called.
	Gate      gate.Gate
	Tasks     peerport.DocumentCarrier
	Published peerport.PublicationListener
	IDs       clientport.IDs
	Now       func() time.Time
}

// Capability serves the approval of the saved settings for their one writer.
type Capability struct {
	dependencies Deps
	// served is guarded by the Gate.
	served settings.Served
}

var _ peerport.DocumentAuthority = (*Capability)(nil)

// New serves nothing until the first publication.
func New(d Deps) *Capability {
	return &Capability{
		dependencies: d,
		served:       settings.Served{Kind: settings.ServedNone},
	}
}

func (d *Capability) serve(served settings.Served) {
	d.dependencies.Gate.Lock()
	defer d.dependencies.Gate.Unlock()
	d.served = served
}

// documentFacts is what a publication of saved says beside its approval.
func documentFacts(saved *document.Object, now time.Time, measured *proof.Controls) *peerport.DocumentFacts {
	return &peerport.DocumentFacts{
		Snapshot:  document.Compact(settings.TaskFacts(saved)),
		NowMillis: now.UnixMilli(),
		Controls:  measured,
	}
}
