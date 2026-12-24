package selftest

import (
	"context"
	"strconv"

	selftestsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/selftest"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/contracts/workspace"
	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// optional is v, or nil for empty.
func optional(v string) *string {
	if v == "" {
		return nil
	}
	copy := v
	return &copy
}

// toWire is the wire report of binding's durable parent. A report outside
// the wire schema is the store unavailable.
func toWire(binding state.SelfTestBinding, report selftestsvc.Report) (*wire.ComputerSelfTestReport, error) {
	out := &wire.ComputerSelfTestReport{OperationId: binding.Identity.OperationID, WorkspaceId: binding.WorkspaceID, ComputerGeneration: envelope.Decimal(binding.ComputerGeneration), Status: report.Status, Steps: make([]wire.ComputerSelfTestStep, 0, len(report.Steps))}
	out.PlanVersion = optional(strconv.FormatUint(uint64(binding.Version), 10))
	for _, step := range report.Steps {
		out.Steps = append(out.Steps, wire.ComputerSelfTestStep{Name: step.Name, Status: step.Status, Code: optional(step.Code), OperationId: optional(step.Operation), Handle: optional(step.Handle), CancelOperationId: optional(step.CancelOperation), DescendantCleanup: optional(step.DescendantCleanup)})
	}
	if envelope.ValidateValue("ComputerSelfTestReport", out) != nil {
		return nil, workspacect.StoreUnavailable()
	}
	return out, nil
}

// planVersion is the requested plan version: 2, 3 or 4 as named, and 1 for
// none or any other value, which old clients send.
func planVersion(v *string) uint8 {
	if v == nil {
		return 1
	}
	switch *v {
	case "2":
		return 2
	case "3":
		return 3
	case "4":
		return 4
	}
	return 1
}

// observe reads one selection's durable parent without dispatching it. A
// generation that is not a canonical safe decimal is invalid; a missing
// slot or a refused read is unavailable.
func (a SelfTest) observe(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
	var in wire.ComputerSelfTestObserve
	if !parse(r, false, "ComputerSelfTestObserve", &in) {
		return envelope.InvalidRequest()
	}
	generation, err := strconv.ParseUint(in.ComputerGeneration, 10, 64)
	if err != nil || generation > state.MaxSafeInteger || strconv.FormatUint(generation, 10) != in.ComputerGeneration {
		return envelope.InvalidRequest()
	}
	slot, err := a.Slot(ctx)
	if err != nil {
		return unavailable()
	}
	owner := slot.Owner()
	binding := state.SelfTestBinding{Identity: state.Identity{Scope: state.ScopeOwnerSettings, OperationID: in.OperationId, OwnerID: owner.OwnerID, ProfileID: owner.ProfileID, ComputerID: owner.ComputerID}, WorkspaceID: in.WorkspaceId, ComputerGeneration: generation, Version: planVersion(in.PlanVersion)}
	report, err := slot.Observe(ctx, binding)
	if err != nil {
		return unavailable()
	}
	return envelope.Result(toWire(binding, report))
}
