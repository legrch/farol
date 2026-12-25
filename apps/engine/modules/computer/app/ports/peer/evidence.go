package peer

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// What the support report reads from the owners of the log and of the settings.

// EvidenceLog reads the retained operations log under the given workspace
// names, with what nobody could record. The counts the named writer saved are
// left out: its owner holds newer ones.
type EvidenceLog interface {
	Retained(ctx context.Context, writer string, labels []audit.Label) (repo.AuditRead, error)
}

// EvidenceSettings is the settings document as it now stands, or the code that
// says why there is none.
type EvidenceSettings interface {
	Shown(ctx context.Context) (*document.Object, string, error)
}
