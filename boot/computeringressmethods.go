package boot

import (
	"context"
	"encoding/json"
	"errors"

	wire "github.com/legrch/farol/gen/desktop/v1"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/transport/desktop"
)

// ingressOutcome forwards to the shared mapper for the Task files that another
// change is migrating; it goes with them.
func ingressOutcome(value any, err error) (*desktop.Outcome, error) {
	return desktop.Result(value, err)
}

// ownerMethods is the closed owner-publication and Settings-read surface.
// It creates no Chat, mutation, process, connector or Task capability.
func (s *ComputerIngress) ownerMethods() map[string]desktop.Method {
	return map[string]desktop.Method{
		"computer.settings.list":     s.settingsListMethod(),
		"computer.settings.inspect":  s.settingsInspectMethod(),
		"computer.settings.search":   s.settingsSearchMethod(),
		"computer.settings.snapshot": s.settingsSnapshotMethod(),
		"computer.continuity.status": {Handle: func(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
			if r.OperationID != "" || ipc.ValidateJSON(r.Body) != nil || wire.Validate("ComputerContinuityStatusRequest", r.Body) != nil {
				return desktop.InvalidRequest()
			}
			value, err := s.continuityStatus(ctx)
			return desktop.Result(value, err)
		}},
		"computer.authority.deactivate": {Handle: func(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
			if r.OperationID == "" || ipc.ValidateJSON(r.Body) != nil || wire.Validate("ComputerAuthorityDeactivateRequest", r.Body) != nil {
				return desktop.InvalidRequest()
			}
			value, err := s.Deactivate(ctx, r.OperationID)
			return desktop.Result(value, err)
		}},
		"computer.authority.publish": {Handle: func(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
			if r.OperationID == "" || ipc.ValidateJSON(r.Body) != nil || wire.Validate("ComputerAuthorityPublishRequest", r.Body) != nil {
				return desktop.InvalidRequest()
			}
			var body wire.ComputerAuthorityPublishRequest
			if json.Unmarshal(r.Body, &body) != nil {
				return desktop.InvalidRequest()
			}
			// Reject the closed existing projection before either root claim or native IO.
			if _, err := parseDesktopApproval(body.Approval, s.ownerID, s.computerID); err != nil {
				return desktop.InvalidRequest()
			}
			value, err := s.Publish(ctx, r.OperationID, body)
			return desktop.Result(value, err)
		}},
	}
}

// Register all methods once before Server.New copies the registry. The holder
// selects only a route minted by this root's known publication+actual admission;
// body IDs and the presence of a registered read capability create no authority.
func (s *ComputerIngress) Methods() map[string]desktop.Method {
	methods := s.ownerMethods()
	for name, method := range s.stopMethods() {
		methods[name] = method
	}
	for name, method := range s.connectionCheckMethods() {
		methods[name] = method
	}

	methods["chat.turn"] = desktop.Method{Handle: func(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
		if r.OperationID == "" || ipc.ValidateJSON(r.Body) != nil || wire.Validate("ChatComputerAdmissionRequest", r.Body) != nil {
			return desktop.InvalidRequest()
		}
		var body wire.ChatComputerAdmissionRequest
		if json.Unmarshal(r.Body, &body) != nil {
			return desktop.InvalidRequest()
		}
		value, err := s.Admit(ctx, r.OperationID, body)
		return desktop.Result(value, err)
	}}
	// Selector closures capture the actual holder, not a nil startup route or a
	// mutable method map; the selected route itself rechecks its immutable fence.
	for _, name := range []string{"computer.workspace.catalogue", "computer.workspace.bootstrap", "computer.workspace.read", "computer.workspace.readdiagnosticauthorize", "computer.workspace.list", "computer.workspace.search"} {
		methods[name] = desktop.Method{Handle: func(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
			selected, err := s.selectedRoute()
			if err != nil {
				var failure *workspacect.Failure
				if errors.As(err, &failure) {
					return &desktop.Outcome{Status: "unavailable", Code: failure.Code}, nil
				}
				return nil, err
			}
			return selected.Methods(s.peer)[name].Handle(ctx, r)
		}}
	}
	for name, method := range s.readAccountMethods() {
		methods[name] = method
	}
	for name, method := range s.readIntentMethods() {
		methods[name] = method
	}
	return methods
}
