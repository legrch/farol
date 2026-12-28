package selftest

import (
	"context"
	"strconv"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/selftest"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var observing = invocation.Call[wire.ComputerSelfTestObserve, *computerv1.SelfTestReport]{
	Request: "ComputerSelfTestObserve", Response: "ComputerSelfTestReport", Ended: ended[wire.ComputerSelfTestObserve],
}

// report is the wire report of binding's durable parent. A report outside
// the wire schema is the store unavailable, as an error of the call.
func report(binding mutation.SelfTestBinding, held service.Report) (*computerv1.SelfTestReport, error) {
	out := &computerv1.SelfTestReport{OperationId: text(binding.Identity.OperationID), WorkspaceId: text(binding.WorkspaceID), ComputerGeneration: binding.ComputerGeneration,
		PlanVersion: optional(strconv.FormatUint(uint64(binding.Version), 10)), Status: text(held.Status), Steps: make([]*computerv1.SelfTestStep, 0, len(held.Steps))}
	for _, step := range held.Steps {
		out.Steps = append(out.Steps, &computerv1.SelfTestStep{Name: text(step.Name), Status: text(step.Status), Code: optional(step.Code), OperationId: optional(step.Operation), Handle: optional(step.Handle), CancelOperationId: optional(step.CancelOperation), DescendantCleanup: optional(step.DescendantCleanup)})
	}
	if !fits("ComputerSelfTestReport", out) {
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

// Observe reads one selection's durable parent without dispatching it. A
// generation past the safe integers is invalid; a missing slot or a refused
// read is unavailable.
func (s *Server) Observe(ctx context.Context, in *computerv1.SelfTestObserve) (*computerv1.SelfTestReport, error) {
	if in.GetComputerGeneration() > mutation.MaxSafeInteger {
		return nil, errRequest
	}
	slot, err := s.selected(ctx)
	if err != nil {
		return nil, err
	}
	owner := slot.Owner()
	binding := mutation.SelfTestBinding{Identity: mutation.Identity{Scope: mutation.ScopeOwnerSettings, OperationID: in.GetOperationId(), OwnerID: owner.OwnerID, ProfileID: owner.ProfileID, ComputerID: owner.ComputerID}, WorkspaceID: in.GetWorkspaceId(), ComputerGeneration: in.GetComputerGeneration(), Version: planVersion(in.PlanVersion)}
	held, err := slot.Observe(ctx, binding)
	if err != nil {
		return nil, errUnavailable
	}
	return report(binding, held)
}
