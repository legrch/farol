package host

import (
	"context"

	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/host"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var entering = invocation.Call[wire.ComputerDesktopEnterRequest, *computerv1.DesktopEnterResponse]{
	Request: "ComputerDesktopEnterRequest", Response: "ComputerDesktopEnterResponse", Ended: ended[wire.ComputerDesktopEnterRequest],
	Result: func(out *computerv1.DesktopEnterResponse) (any, error) {
		return wire.ComputerDesktopEnterResponse{Admission: out.GetAdmission()}, nil
	},
}

// Enter begins a task or an edit. One operation under two kinds is no request.
func (s *Server) Enter(ctx context.Context, in *computerv1.DesktopEnterRequest) (*computerv1.DesktopEnterResponse, error) {
	entered, err := s.owner.Enter(ctx, app.EnterCommand{Operation: in.GetOperationId(), Kind: app.Kind(in.GetKind())})
	if err != nil {
		return nil, err
	}
	if entered.Admission == app.Conflict {
		return nil, errRequest
	}
	return &computerv1.DesktopEnterResponse{Admission: string(entered.Admission)}, nil
}
