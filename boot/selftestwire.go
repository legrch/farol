package boot

import (
	"context"
	"encoding/json"
	"strconv"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/port"
	selftestsvc "github.com/legrch/farol/modules/computer/app/services/selftest"
	"github.com/legrch/farol/modules/computer/app/services/session"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	connectordesktop "github.com/legrch/farol/modules/computer/desktop/connector"
	state "github.com/legrch/farol/modules/computer/domain/mutation"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/transport/desktop"
)

func (s *computerConnector) currentSelfTestSlot(ctx context.Context) (*connectorSlot, error) {
	if s == nil {
		return nil, workspacect.StoreUnavailable()
	}
	out, err := s.session.SelfTestSlot(ctx, session.SelfTestSlotQuery{})
	if err != nil {
		return nil, err
	}
	// Temporary until P9: the self-test family still takes the slot itself. The
	// session service only ever hands out its own slots, so the assertion holds.
	return out.Slot.(*connectorSlot), nil
}

func selfTestWireResult(binding state.SelfTestBinding, report selftestsvc.Report) (*wire.ComputerSelfTestReport, error) {
	out := &wire.ComputerSelfTestReport{OperationId: binding.Identity.OperationID, WorkspaceId: binding.WorkspaceID, ComputerGeneration: desktop.Decimal(binding.ComputerGeneration), Status: report.Status, Steps: make([]wire.ComputerSelfTestStep, 0, len(report.Steps))}
	optional := func(v string) *string {
		if v == "" {
			return nil
		}
		copy := v
		return &copy
	}
	out.PlanVersion = optional(strconv.FormatUint(uint64(binding.Version), 10))
	for _, step := range report.Steps {
		out.Steps = append(out.Steps, wire.ComputerSelfTestStep{Name: step.Name, Status: step.Status, Code: optional(step.Code), OperationId: optional(step.Operation), Handle: optional(step.Handle), CancelOperationId: optional(step.CancelOperation), DescendantCleanup: optional(step.DescendantCleanup)})
	}
	if desktop.ValidateValue("ComputerSelfTestReport", out) != nil {
		return nil, workspacect.StoreUnavailable()
	}
	return out, nil
}

func (s *computerConnector) selfTestMethods() map[string]desktop.Method {
	return map[string]desktop.Method{
		"computer.selftest.marker.history": {Concurrent: true, Handle: func(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
			if r.OperationID != "" || ipc.ValidateJSON(r.Body) != nil || wire.Validate("ComputerSelfTestHistoryRequest", r.Body) != nil {
				return desktop.InvalidRequest()
			}
			var in wire.ComputerSelfTestHistoryRequest
			if json.Unmarshal(r.Body, &in) != nil {
				return desktop.InvalidRequest()
			}
			slot, err := s.currentSelfTestSlot(ctx)
			if err != nil {
				return &desktop.Outcome{Status: "unavailable", Code: "COMPUTER_AUTHORITY_STORE_UNAVAILABLE"}, nil
			}
			entries, err := s.listConnectorSelfTestMarkers(ctx, slot, in.WorkspaceId)
			if err != nil {
				return &desktop.Outcome{Status: "unavailable", Code: "COMPUTER_AUTHORITY_STORE_UNAVAILABLE"}, nil
			}
			result := &wire.ComputerSelfTestMarkerHistory{WorkspaceId: in.WorkspaceId, Entries: make([]wire.ComputerSelfTestMarkerEntry, 0, len(entries))}
			for _, entry := range entries {
				b := entry.Binding
				version := strconv.FormatUint(uint64(b.Version), 10)
				result.Entries = append(result.Entries, wire.ComputerSelfTestMarkerEntry{Selection: wire.ComputerSelfTestObserve{OperationId: b.Identity.OperationID, WorkspaceId: b.WorkspaceID, ComputerGeneration: desktop.Decimal(b.ComputerGeneration), PlanVersion: &version}, Phase: string(entry.Phase)})
			}
			if desktop.ValidateValue("ComputerSelfTestMarkerHistory", result) != nil {
				return &desktop.Outcome{Status: "unavailable", Code: "COMPUTER_AUTHORITY_STORE_UNAVAILABLE"}, nil
			}
			return desktop.Result(result, nil)
		}},
		"computer.selftest.marker.begin": {Concurrent: true, Handle: func(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
			if r.OperationID == "" || ipc.ValidateJSON(r.Body) != nil || wire.Validate("ComputerSelfTestStart", r.Body) != nil {
				return desktop.InvalidRequest()
			}
			var in wire.ComputerSelfTestStart
			if json.Unmarshal(r.Body, &in) != nil {
				return desktop.InvalidRequest()
			}
			slot, err := s.currentSelfTestSlot(ctx)
			if err != nil {
				return &desktop.Outcome{Status: "unavailable", Code: "COMPUTER_AUTHORITY_STORE_UNAVAILABLE"}, nil
			}
			execution, err := s.selectSelfTest(ctx, slot, in.WorkspaceId, r.OperationID, connectordesktop.PublicationFromWire(in.Publication))
			if err != nil {
				return &desktop.Outcome{Status: "refused", Code: "COMPUTER_SELFTEST_UNAVAILABLE"}, nil
			}
			repo, ok := s.mutations.dependencies.repository.(port.SelfTestMarkerRepository)
			if !ok || repo == nil {
				return &desktop.Outcome{Status: "unavailable", Code: "COMPUTER_AUTHORITY_STORE_UNAVAILABLE"}, nil
			}
			if !execution.AdmitMarker(ctx, repo) {
				return &desktop.Outcome{Status: "unknown", Code: "COMPUTER_SELFTEST_MARKER_UNKNOWN"}, nil
			}
			version := strconv.FormatUint(uint64(execution.Binding().Version), 10)
			return desktop.Result(&wire.ComputerSelfTestObserve{OperationId: r.OperationID, WorkspaceId: in.WorkspaceId, ComputerGeneration: in.Publication.Generation, PlanVersion: &version}, nil)
		}},
		"computer.selftest.history": {Concurrent: true, Handle: func(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
			if r.OperationID != "" || ipc.ValidateJSON(r.Body) != nil || wire.Validate("ComputerSelfTestHistoryRequest", r.Body) != nil {
				return desktop.InvalidRequest()
			}
			var in wire.ComputerSelfTestHistoryRequest
			if json.Unmarshal(r.Body, &in) != nil {
				return desktop.InvalidRequest()
			}
			slot, err := s.currentSelfTestSlot(ctx)
			if err != nil {
				return &desktop.Outcome{Status: "unavailable", Code: "COMPUTER_AUTHORITY_STORE_UNAVAILABLE"}, nil
			}
			entries, err := s.listConnectorSelfTests(ctx, slot, in.WorkspaceId)
			if err != nil {
				return &desktop.Outcome{Status: "unavailable", Code: "COMPUTER_AUTHORITY_STORE_UNAVAILABLE"}, nil
			}
			result := &wire.ComputerSelfTestHistory{WorkspaceId: in.WorkspaceId, Entries: make([]wire.ComputerSelfTestHistoryEntry, 0, len(entries))}
			for _, entry := range entries {
				binding := entry.Binding
				version := strconv.FormatUint(uint64(binding.Version), 10)
				result.Entries = append(result.Entries, wire.ComputerSelfTestHistoryEntry{Selection: wire.ComputerSelfTestObserve{OperationId: binding.Identity.OperationID, WorkspaceId: binding.WorkspaceID, ComputerGeneration: desktop.Decimal(binding.ComputerGeneration), PlanVersion: &version}, Phase: string(entry.Phase)})
			}
			if desktop.ValidateValue("ComputerSelfTestHistory", result) != nil {
				return &desktop.Outcome{Status: "unavailable", Code: "COMPUTER_AUTHORITY_STORE_UNAVAILABLE"}, nil
			}
			return desktop.Result(result, nil)
		}},
		"computer.selftest.reserve": {Concurrent: true, Handle: func(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
			if r.OperationID == "" || ipc.ValidateJSON(r.Body) != nil || wire.Validate("ComputerSelfTestStart", r.Body) != nil {
				return desktop.InvalidRequest()
			}
			var in wire.ComputerSelfTestStart
			if json.Unmarshal(r.Body, &in) != nil {
				return desktop.InvalidRequest()
			}
			slot, err := s.currentSelfTestSlot(ctx)
			if err != nil {
				return &desktop.Outcome{Status: "unavailable", Code: "COMPUTER_AUTHORITY_STORE_UNAVAILABLE"}, nil
			}
			execution, err := s.reservedSelfTest(slot, in.WorkspaceId, r.OperationID, connectordesktop.PublicationFromWire(in.Publication))
			if err != nil || !execution.HasLiveMarker() {
				return &desktop.Outcome{Status: "refused", Code: "COMPUTER_SELFTEST_UNAVAILABLE"}, nil
			}
			if !execution.ReserveForStart(ctx) {
				return &desktop.Outcome{Status: "unknown", Code: "COMPUTER_SELFTEST_RESERVATION_UNKNOWN"}, nil
			}
			version := strconv.FormatUint(uint64(execution.Binding().Version), 10)
			return desktop.Result(&wire.ComputerSelfTestObserve{OperationId: r.OperationID, WorkspaceId: in.WorkspaceId, ComputerGeneration: in.Publication.Generation, PlanVersion: &version}, nil)
		}},
		"computer.selftest.start": {Concurrent: true, Handle: func(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
			if r.OperationID == "" || ipc.ValidateJSON(r.Body) != nil || wire.Validate("ComputerSelfTestStart", r.Body) != nil {
				return desktop.InvalidRequest()
			}
			var in wire.ComputerSelfTestStart
			if json.Unmarshal(r.Body, &in) != nil {
				return desktop.InvalidRequest()
			}
			slot, err := s.currentSelfTestSlot(ctx)
			if err != nil {
				return &desktop.Outcome{Status: "unavailable", Code: "COMPUTER_AUTHORITY_STORE_UNAVAILABLE"}, nil
			}
			execution, err := s.reservedSelfTest(slot, in.WorkspaceId, r.OperationID, connectordesktop.PublicationFromWire(in.Publication))
			if err != nil {
				return &desktop.Outcome{Status: "refused", Code: "COMPUTER_SELFTEST_UNAVAILABLE"}, nil
			}
			_ = execution.ExecuteReserved(ctx)
			// Only a freshly authorized read of the durable parent is disclosed.
			report, err := s.observeConnectorSelfTest(ctx, slot, execution.Binding())
			if err != nil {
				report = selftestsvc.Report{Status: "unknown"}
			}
			result, err := selfTestWireResult(execution.Binding(), report)
			return desktop.Result(result, err)
		}},
		"computer.selftest.observe": {Concurrent: true, Handle: func(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
			if r.OperationID != "" || ipc.ValidateJSON(r.Body) != nil || wire.Validate("ComputerSelfTestObserve", r.Body) != nil {
				return desktop.InvalidRequest()
			}
			var in wire.ComputerSelfTestObserve
			if json.Unmarshal(r.Body, &in) != nil {
				return desktop.InvalidRequest()
			}
			generation, err := strconv.ParseUint(in.ComputerGeneration, 10, 64)
			if err != nil || generation > state.MaxSafeInteger || strconv.FormatUint(generation, 10) != in.ComputerGeneration {
				return desktop.InvalidRequest()
			}
			slot, err := s.currentSelfTestSlot(ctx)
			if err != nil {
				return &desktop.Outcome{Status: "unavailable", Code: "COMPUTER_AUTHORITY_STORE_UNAVAILABLE"}, nil
			}
			version := uint8(1)
			if in.PlanVersion != nil {
				switch *in.PlanVersion {
				case "2":
					version = 2
				case "3":
					version = 3
				case "4":
					version = 4
				}
			}
			binding := state.SelfTestBinding{Identity: state.Identity{Scope: state.ScopeOwnerSettings, OperationID: in.OperationId, OwnerID: s.root.ownerID, ProfileID: s.root.peer.ProfileId, ComputerID: s.root.computerID}, WorkspaceID: in.WorkspaceId, ComputerGeneration: generation, Version: version}
			report, err := s.observeConnectorSelfTest(ctx, slot, binding)
			if err != nil {
				return &desktop.Outcome{Status: "unavailable", Code: "COMPUTER_AUTHORITY_STORE_UNAVAILABLE"}, nil
			}
			result, err := selfTestWireResult(binding, report)
			return desktop.Result(result, err)
		}},
	}
}
