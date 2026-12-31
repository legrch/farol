package host

import (
	"context"

	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var leaving = invocation.Call[wire.ComputerDesktopLeaveRequest, *computerv1.DesktopLeaveResponse]{
	Request: "ComputerDesktopLeaveRequest", Response: "Empty", Ended: ended[wire.ComputerDesktopLeaveRequest],
}

// Leave ends a task or an edit.
func (s *Server) Leave(_ context.Context, in *computerv1.DesktopLeaveRequest) (*computerv1.DesktopLeaveResponse, error) {
	s.owner.Leave(in.GetOperationId())
	return &computerv1.DesktopLeaveResponse{}, nil
}
