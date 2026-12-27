package evidence

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	settings "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// Document is what the settings owner answers of its document.
type Document interface {
	Snapshot(context.Context, settings.SnapshotQuery) (*settings.SnapshotResult, error)
}

// Settings reads the settings document from its owner.
type Settings struct{ Owner Document }

var _ peer.EvidenceSettings = Settings{}

// Shown is the document as it now stands, or why there is none.
func (s Settings) Shown(ctx context.Context) (*document.Object, string, error) {
	shown, err := s.Owner.Snapshot(ctx, settings.SnapshotQuery{})
	if err != nil {
		return nil, "", err
	}
	return shown.Document, shown.Error, nil
}
