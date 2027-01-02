package owner

import (
	"context"

	ownersvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/owner"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var stopping = invocation.Call[wire.ComputerOwnedCommandStop, *computerv1.OwnedCommandStopped]{Response: "ComputerOwnedCommandStopped"}

func (s *Server) Stop(ctx context.Context, in *computerv1.OwnedCommandStop) (*computerv1.OwnedCommandStopped, error) {
	result, err := s.processes.Stop(ctx, ownersvc.StopCommand{OperationID: in.GetCommandId()})
	if err != nil {
		return nil, err
	}
	return &computerv1.OwnedCommandStopped{
		CommandId: in.GetCommandId(),
		Ended:     result.Ended,
	}, nil
}
