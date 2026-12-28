package settings

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// Evidence is the settings document as the support report reads it.
type Evidence struct{ Settings *Service }

var _ peer.EvidenceSettings = Evidence{}

// Shown is the document as it now stands, or why there is none.
func (e Evidence) Shown(ctx context.Context) (*document.Object, string, error) {
	shown, err := e.Settings.Snapshot(ctx, SnapshotQuery{})
	if err != nil {
		return nil, "", err
	}
	return shown.Document, shown.Error, nil
}
