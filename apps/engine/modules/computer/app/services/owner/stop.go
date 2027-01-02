package owner

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

// StopCommand names the command by the operation it was started under.
type StopCommand struct {
	OperationID string
}

// StopResult says whether the command had already ended.
type StopResult struct {
	Ended bool
}

// Stop asks the command to end, at most once in its life.
func (s *Service) Stop(ctx context.Context, cmd StopCommand) (*StopResult, error) {
	if !s.d.Valid(cmd.OperationID) {
		return nil, &domain.ProcessFailure{Code: "PROCESS_INPUT_INVALID"}
	}
	bounded, cancel := s.d.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	ended, err := s.d.Commands.StopOwned(bounded, cmd.OperationID)
	if err != nil {
		return nil, err
	}
	return &StopResult{Ended: ended}, nil
}
