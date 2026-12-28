package selftest

import (
	"context"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/selftest"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var starting = invocation.Call[wire.ComputerSelfTestStart, *computerv1.SelfTestReport]{
	Request: "ComputerSelfTestStart", Response: "ComputerSelfTestReport", Ended: ended[wire.ComputerSelfTestStart],
}

// Start executes the reserved selection at most once and discloses only a
// freshly authorized read of its durable parent; a failed read is an
// unknown report.
func (s *Server) Start(ctx context.Context, in *computerv1.SelfTestStart) (*computerv1.SelfTestReport, error) {
	slot, err := s.selected(ctx)
	if err != nil {
		return nil, err
	}
	execution, err := slot.Reserved(in.GetWorkspaceId(), invocation.Operation(ctx), publication(in.GetPublication()))
	if err != nil {
		return nil, errRefused
	}
	_ = execution.ExecuteReserved(ctx)
	held, err := slot.Observe(ctx, execution.Binding())
	if err != nil {
		held = service.Report{Status: "unknown"}
	}
	return report(execution.Binding(), held)
}
