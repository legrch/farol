package fence

import (
	"context"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
)

type QuarantineCommand struct{ OperationID string }

type QuarantineResult struct{}

// Quarantine gives a marker up without removing it: the end of its command is
// not proven, so it fences this owner too.
func (s *Service) Quarantine(_ context.Context, cmd QuarantineCommand) (*QuarantineResult, error) {
	s.keep(domain.Shell(cmd.OperationID), false)
	return &QuarantineResult{}, nil
}
