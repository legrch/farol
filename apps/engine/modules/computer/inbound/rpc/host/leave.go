package host

import (
	"context"

	"github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var leaving = invocation.Call[wire.ComputerDesktopLeaveRequest, *computer.DesktopLeaveResponse]{
	Response: "Empty",
}

// Leave ends a task.
func (s *Server) Leave(_ context.Context, in *computer.DesktopLeaveRequest) (*computer.DesktopLeaveResponse, error) {
	s.owner.Leave(in.GetOperationId())
	return &computer.DesktopLeaveResponse{}, nil
}
