package owner

import (
	"context"

	ownersvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/owner"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var stopping = invocation.Call[wire.ComputerOwnedCommandStop, *computer.OwnedCommandStopped]{Response: "ComputerOwnedCommandStopped"}

func (s *Server) Stop(ctx context.Context, in *computer.OwnedCommandStop) (*computer.OwnedCommandStopped, error) {
	client := identity.ChatGPT
	if in.Client != nil {
		if in.GetClient() != string(identity.ClaudeLocal) {
			return nil, &domain.ProcessFailure{Code: "PROCESS_INPUT_INVALID"}
		}
		client = identity.ClaudeLocal
	}
	result, err := s.processes.StopProcess(ctx, ownersvc.StopProcessCommand{
		OperationID: in.GetCommandId(),
		Client:      client,
	})
	if err != nil {
		return nil, err
	}
	return &computer.OwnedCommandStopped{
		CommandId: in.GetCommandId(),
		Ended:     result.Ended,
		Client:    in.Client,
	}, nil
}
