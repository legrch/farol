package fence

import (
	"context"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
)

type ClearCommand struct{ OperationID string }

type ClearResult struct{}

// Clear removes the marker of a command this owner reserved and proved over.
func (s *Service) Clear(_ context.Context, cmd ClearCommand) (*ClearResult, error) {
	name := domain.Shell(cmd.OperationID)
	if !s.owns(name) {
		return nil, domain.ErrOwner
	}
	removed, err := s.files.Remove(name)
	if err != nil {
		return nil, changed(err, removed)
	}
	if !removed {
		return nil, domain.ErrOwner
	}
	if err := s.files.Sync(); err != nil {
		return nil, domain.Doubtful(err)
	}
	s.keep(name, false)
	return &ClearResult{}, nil
}
