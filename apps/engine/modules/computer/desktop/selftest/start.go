package selftest

import (
	"context"

	selftestsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/selftest"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/transport/desktop"
)

// start executes the reserved selection at most once and discloses only a
// freshly authorized read of its durable parent; a failed read is an
// unknown report.
func (a SelfTest) start(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
	var in wire.ComputerSelfTestStart
	if !parse(r, true, "ComputerSelfTestStart", &in) {
		return desktop.InvalidRequest()
	}
	slot, err := a.Slot(ctx)
	if err != nil {
		return unavailable()
	}
	execution, err := slot.Reserved(in.WorkspaceId, r.OperationID, publication(in.Publication))
	if err != nil {
		return refused()
	}
	_ = execution.ExecuteReserved(ctx)
	report, err := slot.Observe(ctx, execution.Binding())
	if err != nil {
		report = selftestsvc.Report{Status: "unknown"}
	}
	return desktop.Result(toWire(execution.Binding(), report))
}
