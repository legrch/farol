package host

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/host"
	"github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var entering = invocation.Call[wire.ComputerDesktopEnterRequest, *computer.DesktopEnterResponse]{
	Response: "ComputerDesktopEnterResponse",
}

// Enter begins a task. One operation under two kinds is no request.
func (s *Server) Enter(_ context.Context, in *computer.DesktopEnterRequest) (*computer.DesktopEnterResponse, error) {
	admission := s.owner.Enter(in.GetOperationId(), host.Kind(in.GetKind()))
	if admission == host.Conflict {
		return nil, invocation.ErrRequest
	}
	return &computer.DesktopEnterResponse{Admission: string(admission)}, nil
}
