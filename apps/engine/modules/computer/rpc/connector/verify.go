package connector

import (
	"context"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/session"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var verifying = invocation.Call[wire.ComputerConnectorVerify, *computerv1.ConnectorVerificationState]{
	Request: "ComputerConnectorVerify", Response: "ComputerConnectorVerificationState", Ended: ended[wire.ComputerConnectorVerify],
}

// Verify answers the challenge of the socket's own slot over one folder.
func (s *Server) Verify(ctx context.Context, in *computerv1.ConnectorVerify) (*computerv1.ConnectorVerificationState, error) {
	return s.verify(ctx, service.VerifyCommand{Challenge: in.GetChallenge(), WorkspaceID: in.GetWorkspaceId(), CallID: in.GetCallId()})
}

func (s *Server) verify(ctx context.Context, command service.VerifyCommand) (*computerv1.ConnectorVerificationState, error) {
	command.Slot = s.slot
	verified, err := s.session.Verify(ctx, command)
	if err != nil {
		return nil, err
	}
	return state(verified.State), nil
}
