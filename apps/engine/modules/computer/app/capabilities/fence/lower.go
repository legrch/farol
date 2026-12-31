package fence

import (
	"context"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
)

// Lower removes the record of exactly this operation.
func (s *Capability) Lower(_ context.Context, operationID string) error {
	removed, err := s.files.Remove(domain.Name(operationID))
	if err != nil {
		return changed(err, removed)
	}
	if removed {
		if err := s.files.Sync(); err != nil {
			return domain.Doubtful(err)
		}
	}
	return nil
}
