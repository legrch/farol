package owner

import (
	"context"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

// StopProcessCommand names the command by the operation it was started under.
type StopProcessCommand struct {
	OperationID string
	Client      identity.Client
}

// StopProcessResult says whether the command had already ended.
type StopProcessResult struct {
	Ended bool
}

// StopProcess asks the command to end, at most once in its life.
func (s *Service) StopProcess(ctx context.Context, cmd StopProcessCommand) (*StopProcessResult, error) {
	if !identity.OperationID(cmd.OperationID) {
		return nil, &domain.ProcessFailure{Code: "PROCESS_INPUT_INVALID"}
	}
	bounded, cancel := s.d.Deadlines.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	ended, err := s.d.Commands.StopOwned(bounded, capabilityport.StopOwnedParams{
		Client:      cmd.Client,
		OperationID: cmd.OperationID,
	})
	if err != nil {
		return nil, err
	}
	return &StopProcessResult{Ended: ended}, nil
}
