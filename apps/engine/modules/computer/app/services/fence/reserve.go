package fence

import (
	"context"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
)

type ReserveCommand struct{ OperationID string }

type ReserveResult struct{}

// Reserve marks a shell command durably, under an acquired admission and before
// its dispatch. From here a crash leaves its outcome unknown, and only this
// owner may still work beside the marker.
func (s *Service) Reserve(_ context.Context, cmd ReserveCommand) (*ReserveResult, error) {
	if !domain.Reservable(cmd.OperationID) {
		return nil, domain.ErrShellID
	}
	name := domain.Shell(cmd.OperationID)
	if err := s.files.Reserve(name, cmd.OperationID); err != nil {
		return nil, domain.Refused(err)
	}
	s.keep(name, true)
	return &ReserveResult{}, nil
}
