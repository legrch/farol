package fence

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
)

// Lower removes the record of exactly this operation.
func (s *Capability) Lower(_ context.Context, operationID string) error {
	removed, err := s.files.RemoveEntry(fence.Name(operationID))
	if err != nil {
		return changed(err, removed)
	}
	if removed {
		if err := s.files.SyncEntries(); err != nil {
			return fence.Doubtful(err)
		}
	}
	return nil
}
