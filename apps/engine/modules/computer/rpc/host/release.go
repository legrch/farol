package host

import (
	"context"

	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/host"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var leaving = invocation.Call[wire.ComputerDesktopLeaveRequest, *computerv1.DesktopLeaveResponse]{
	Request: "ComputerDesktopLeaveRequest", Response: "Empty", Ended: ended[wire.ComputerDesktopLeaveRequest],
	Result: func(*computerv1.DesktopLeaveResponse) (any, error) { return wire.Empty{}, nil },
}

// Leave ends a task or an edit.
func (s *Server) Leave(ctx context.Context, in *computerv1.DesktopLeaveRequest) (*computerv1.DesktopLeaveResponse, error) {
	if _, err := s.owner.Leave(ctx, app.LeaveCommand{Operation: in.GetOperationId()}); err != nil {
		return nil, err
	}
	return &computerv1.DesktopLeaveResponse{}, nil
}
