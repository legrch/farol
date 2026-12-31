// Package document serves the approval of the saved settings for their one
// writer: a second, small owner beside the publication of the root, with its own
// gate and the last served publication.
package document

import (
	"time"

	"github.com/legrch/farol/apps/engine/kernel/app/port/gate"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// Dependencies are what the publications of the settings document need beside
// their root. Gate is a lock of their own. Tasks derives what a publication
// carries for the owner of the tasks, and Published, where it is given, is told
// of each acknowledged one.
type Dependencies struct {
	Root capability.DocumentPublication
	// Gate is the lock of the served publication, under which nothing is called.
	Gate      gate.Gate
	Tasks     peer.DocumentCarrier
	Published func()
	NewID     func() (string, error)
	Now       func() time.Time
}

// Capability serves the approval of the saved settings for their one writer.
type Capability struct {
	dependencies Dependencies
	// served is guarded by the Gate.
	served settings.Served
}

var _ peer.DocumentAuthority = (*Capability)(nil)

// New serves nothing until the first publication.
func New(d Dependencies) *Capability {
	return &Capability{dependencies: d, served: settings.Served{Kind: settings.ServedNone}}
}

func (d *Capability) serve(served settings.Served) {
	d.dependencies.Gate.Lock()
	defer d.dependencies.Gate.Unlock()
	d.served = served
}

// documentFacts is what a publication of saved says beside its approval.
func documentFacts(saved *document.Object, now time.Time, measured *settings.Controls) *peer.DocumentFacts {
	return &peer.DocumentFacts{Snapshot: document.Compact(settings.TaskFacts(saved)), NowMillis: now.UnixMilli(), Controls: measured}
}
