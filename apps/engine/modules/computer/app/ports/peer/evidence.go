package peer

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

type ShownResult struct {
	Document *document.Object
	Code     string
}

// EvidenceSettings is the settings document as it now stands, or the code that
// says why there is none.
type EvidenceSettings interface {
	Shown(ctx context.Context) (*ShownResult, error)
}
