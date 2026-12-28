package selftest

import (
	"context"
	"strconv"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/selftest"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var reserving = invocation.Call[wire.ComputerSelfTestStart, *computerv1.SelfTestObserve]{
	Request: "ComputerSelfTestStart", Response: "ComputerSelfTestObserve", Ended: ended[wire.ComputerSelfTestStart],
}

// reserved is the selection a marker or reservation admitted.
func reserved(ctx context.Context, in *computerv1.SelfTestStart, execution *service.Execution) (*computerv1.SelfTestObserve, error) {
	generation, err := strconv.ParseUint(in.GetPublication().GetGeneration(), 10, 64)
	if err != nil {
		return nil, err
	}
	version := strconv.FormatUint(uint64(execution.Binding().Version), 10)
	return &computerv1.SelfTestObserve{OperationId: invocation.Operation(ctx), WorkspaceId: in.GetWorkspaceId(), ComputerGeneration: generation, PlanVersion: &version}, nil
}

// Reserve durably reserves the original selection's start once. Only a
// retained selection with a live marker reserves; a reservation not
// admitted now is unknown, never retried.
func (s *Server) Reserve(ctx context.Context, in *computerv1.SelfTestStart) (*computerv1.SelfTestObserve, error) {
	slot, err := s.selected(ctx)
	if err != nil {
		return nil, err
	}
	execution, err := slot.Reserved(in.GetWorkspaceId(), invocation.Operation(ctx), publication(in.GetPublication()))
	if err != nil || !execution.HasLiveMarker() {
		return nil, errRefused
	}
	if !execution.ReserveForStart(ctx) {
		return nil, errReservation
	}
	return reserved(ctx, in, execution)
}
