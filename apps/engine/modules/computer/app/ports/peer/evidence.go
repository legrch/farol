package peer

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// What the support report reads from the owner of the settings.

// EvidenceSettings is the settings document as it now stands, or the code that
// says why there is none.
type EvidenceSettings interface {
	Shown(ctx context.Context) (*document.Object, string, error)
}
