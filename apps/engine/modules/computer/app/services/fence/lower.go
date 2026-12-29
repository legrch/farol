package fence

import (
	"context"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
)

type LowerCommand struct{ OperationID string }

type LowerResult struct{}

// Lower removes the record of exactly this operation.
func (s *Service) Lower(_ context.Context, cmd LowerCommand) (*LowerResult, error) {
	removed, err := s.files.Remove(domain.Name(cmd.OperationID))
	if err != nil {
		return nil, changed(err, removed)
	}
	if removed {
		if err := s.files.Sync(); err != nil {
			return nil, domain.Doubtful(err)
		}
	}
	return &LowerResult{}, nil
}
