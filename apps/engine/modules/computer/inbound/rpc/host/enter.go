package host

import (
	"context"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/host"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var entering = invocation.Call[wire.ComputerDesktopEnterRequest, *computerv1.DesktopEnterResponse]{
	Request: "ComputerDesktopEnterRequest", Response: "ComputerDesktopEnterResponse", Ended: ended[wire.ComputerDesktopEnterRequest],
}

// Enter begins a task or an edit. One operation under two kinds is no request.
func (s *Server) Enter(_ context.Context, in *computerv1.DesktopEnterRequest) (*computerv1.DesktopEnterResponse, error) {
	admission := s.owner.Enter(in.GetOperationId(), domain.Kind(in.GetKind()))
	if admission == domain.Conflict {
		return nil, invocation.ErrRequest
	}
	return &computerv1.DesktopEnterResponse{Admission: string(admission)}, nil
}
