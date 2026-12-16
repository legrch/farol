package connector

import (
	"context"
	"encoding/json"
	"errors"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/port"
	mutationsvc "github.com/legrch/farol/modules/computer/app/services/mutation"
	mutationct "github.com/legrch/farol/modules/computer/contracts/mutation"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	"github.com/legrch/farol/modules/computer/domain/authority"
	domain "github.com/legrch/farol/modules/computer/domain/connector"
	state "github.com/legrch/farol/modules/computer/domain/mutation"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/transport/desktop"
)

// Mutation is the connector mutation socket methods of one live slot.
type Mutation struct {
	// Connector returns the mutation operations over the root's current
	// state; it is called once per request.
	Connector func() *mutationsvc.Connector
	Slot      port.Slot
	// Check confirms that a request's execution still names the live slot.
	Check func(context.Context, domain.Execution) error
}

// mutationTarget is the operation's relative path and kind.
func mutationTarget(op mutationct.Operation) (string, state.Kind) {
	switch v := op.(type) {
	case mutationct.Write:
		return v.RelativePath, state.WriteKind
	case mutationct.Edit:
		return v.RelativePath, state.EditKind
	case mutationct.Remove:
		return v.RelativePath, state.RemoveKind
	default:
		return "", ""
	}
}

// Original correlation remains separate from the current request. In particular,
// reconnect may read an older result but cannot rewrite its host/call provenance.
// MutationResult is one mutation result's wire form under the slot's
// current execution. Original correlation remains separate from the current
// request; a result crossed with its request is an error.
func MutationResult(slot port.Slot, call, operation, workspace, path string, input mutationct.Operation, out *mutationct.ConnectorResponse) (*wire.ComputerConnectorMutationResponse, error) {
	invalid := func() (*wire.ComputerConnectorMutationResponse, error) {
		return nil, errors.New("connector_mutation_result_crossed")
	}
	if slot == nil || out == nil || out.OperationID != operation || out.WorkspaceID != workspace || out.RelativePath != path || out.ComputerGeneration > state.MaxSafeInteger {
		return invalid()
	}
	o := out.Origin
	if o.ConnectorGeneration == 0 || o.TaskEpoch == 0 || o.TaskEpoch > state.MaxSafeInteger || o.Generation == 0 || o.Generation > state.MaxSafeInteger {
		return invalid()
	}
	current := slot.Execution()
	origin := wire.ComputerConnectorMutationOrigin{
		Binding:   wire.ComputerConnectorBinding{BuildId: o.BuildID, ProfileId: slot.Binding().ProfileID, BackendGeneration: o.BackendGeneration, RuntimeId: o.RuntimeID, ConnectorGeneration: desktop.Decimal(o.ConnectorGeneration)},
		Execution: wire.ComputerConnectorExecution{OwnerId: current.OwnerID, SessionId: o.SessionID, TaskId: o.TaskID, TaskEpoch: desktop.Decimal(o.TaskEpoch), ParticipantId: o.ParticipantID, TurnId: o.TurnID, Generation: desktop.Decimal(o.Generation)},
		CallId:    o.CallID, Operation: o.Operation,
	}
	var before *string
	if input != nil {
		_, kind := mutationTarget(input)
		if BindingFromWire(origin.Binding) != slot.Binding() || ExecutionFromWire(origin.Execution) != current || origin.CallId != call || origin.Operation != string(kind) || desktop.Decimal(out.ComputerGeneration) != slot.Publication().Generation {
			return invalid()
		}
		switch v := input.(type) {
		case mutationct.Write:
			before = v.ExpectedSHA256
		case mutationct.Edit:
			before = &v.ExpectedSHA256
		case mutationct.Remove:
			before = &v.ExpectedSHA256
		default:
			return invalid()
		}
	}
	result := &wire.ComputerConnectorMutationResponse{Execution: ExecutionToWire(current), CallId: call, OperationId: operation, WorkspaceId: workspace, RelativePath: path, ComputerGeneration: desktop.Decimal(out.ComputerGeneration), Origin: origin, Phase: out.Phase, Publication: out.Publication}
	switch out.Phase {
	case "completed":
		v := out.Receipt
		if v == nil || out.Failure != nil || v.Operation != origin.Operation || v.RelativePath != path || v.Bytes > 8*1024*1024 || v.Replacements > 256 ||
			(v.Operation == "write" && v.Replacements != 0) || (v.Operation == "edit" && (v.Replacements == 0 || v.BeforeSHA256 == nil)) {
			return invalid()
		}
		if input != nil && ((before == nil) != (v.BeforeSHA256 == nil) || before != nil && *before != *v.BeforeSHA256) {
			return invalid()
		}
		if v.Operation == "remove" {
			if v.BeforeSHA256 == nil || v.Bytes != 0 || v.Replacements != 0 || v.AfterSHA256 != "" {
				return invalid()
			}
			result.RemoveReceipt = &wire.ComputerRemoveReceipt{Operation: "remove", RelativePath: v.RelativePath, BeforeSHA256: *v.BeforeSHA256}
		} else {
			result.Receipt = &wire.ComputerMutationReceipt{Operation: v.Operation, RelativePath: v.RelativePath, Bytes: desktop.Decimal(v.Bytes), Replacements: v.Replacements, AfterSHA256: v.AfterSHA256}
			if v.BeforeSHA256 != nil {
				hash := *v.BeforeSHA256
				result.Receipt.BeforeSHA256 = &hash
			}
		}
	case "failed", "outcome_unknown":
		v := out.Failure
		if v == nil || out.Receipt != nil || v.Retry != "never" || (out.Phase == "outcome_unknown") != (v.Code == "WORKSPACE_MUTATION_OUTCOME_UNKNOWN") {
			return invalid()
		}
		result.Failure = &wire.ComputerMutationFailure{Code: v.Code, Source: v.Source, Retry: "never"}
	default:
		return invalid()
	}
	data, err := json.Marshal(result)
	if err != nil || len(data) > 64*1024 || wire.Validate("ComputerConnectorMutationResponse", data) != nil {
		return invalid()
	}
	return result, nil
}

func mutationOutcome(value *wire.ComputerConnectorMutationResponse, err error) (*desktop.Outcome, error) {
	if err != nil {
		var unsettled *mutationsvc.Unsettled
		if errors.As(err, &unsettled) {
			return &desktop.Outcome{Status: "unknown", Code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN"}, nil
		}
		return MutationOutcome(nil, err)
	}
	return desktop.Result(value, nil)
}

// MutationOutcome maps one Settings or connector mutation result or error to
// its outcome. A mutation, workspace or authority failure keeps its code and
// is refused, except an unknown mutation outcome; any other error is
// returned unchanged.
func MutationOutcome(value any, err error) (*desktop.Outcome, error) {
	if err == nil {
		return desktop.Result(value, nil)
	}
	var mutation *mutationct.Failure
	var workspace *workspacect.Failure
	var policy *authority.Failure
	code := ""
	switch {
	case errors.As(err, &mutation):
		code = mutation.Code
	case errors.As(err, &workspace):
		code = workspace.Code
	case errors.As(err, &policy):
		code = policy.Code
	default:
		return nil, err
	}
	status := "refused"
	if code == "WORKSPACE_MUTATION_OUTCOME_UNKNOWN" {
		status = "unknown"
	}
	return &desktop.Outcome{Status: status, Code: code}, nil
}

// Methods is the write, edit, remove and mutation read methods.
func (m Mutation) Methods() map[string]desktop.Method {
	if m.Connector == nil || m.Slot == nil || m.Check == nil {
		return nil
	}
	slot := m.Slot
	execute := func(ctx context.Context, r desktop.Request, current domain.Execution, call, workspace string, op mutationct.Operation) (*desktop.Outcome, error) {
		if err := m.Check(ctx, current); err != nil {
			return mutationOutcome(nil, err)
		}
		out, err := mutationct.ConnectorMutate(m.Connector().Mutate(ctx, mutationsvc.MutateCommand{Slot: slot, OperationID: r.OperationID, CallID: call,
			Request: mutationct.AppConnectorRequest(mutationct.ConnectorRequest{WorkspaceID: workspace, Operation: op})}))
		if err != nil {
			outcome, failure := mutationOutcome(nil, err)
			path, _ := mutationTarget(op)
			return outcome.WithRefusalReason(func(code string) string {
				return authority.WriteRefusalReason(code, slot.Sealed(), workspace, path)
			}), failure
		}
		path, _ := mutationTarget(op)
		result, err := MutationResult(slot, call, r.OperationID, workspace, path, op, out)
		return mutationOutcome(result, err)
	}
	valid := func(r desktop.Request, name string, effect bool) bool {
		return (r.OperationID != "") == effect && len(r.Body) <= 512*1024 && ipc.ValidateJSON(r.Body) == nil && wire.Validate(name, r.Body) == nil
	}
	return map[string]desktop.Method{
		"computer.workspace.write": {Concurrent: true, Handle: func(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
			if !valid(r, "ComputerConnectorWrite", true) {
				return desktop.InvalidRequest()
			}
			var in wire.ComputerConnectorWrite
			if json.Unmarshal(r.Body, &in) != nil {
				return desktop.InvalidRequest()
			}
			return execute(ctx, r, ExecutionFromWire(in.Execution), in.CallId, in.WorkspaceId, mutationct.Write{RelativePath: in.RelativePath, Content: in.Content, ExpectedSHA256: in.ExpectedSHA256})
		}},
		"computer.workspace.edit": {Concurrent: true, Handle: func(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
			if !valid(r, "ComputerConnectorEdit", true) {
				return desktop.InvalidRequest()
			}
			var in wire.ComputerConnectorEdit
			if json.Unmarshal(r.Body, &in) != nil || len(in.Edits) == 0 || len(in.Edits) > 256 {
				return desktop.InvalidRequest()
			}
			edits := make([]mutationct.TextEdit, len(in.Edits))
			for i, v := range in.Edits {
				edits[i] = mutationct.TextEdit{OldText: v.OldText, NewText: v.NewText}
			}
			return execute(ctx, r, ExecutionFromWire(in.Execution), in.CallId, in.WorkspaceId, mutationct.Edit{RelativePath: in.RelativePath, ExpectedSHA256: in.ExpectedSHA256, Edits: edits})
		}},
		"computer.workspace.remove": {Concurrent: true, Handle: func(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
			if !valid(r, "ComputerConnectorRemove", true) {
				return desktop.InvalidRequest()
			}
			var in wire.ComputerConnectorRemove
			if json.Unmarshal(r.Body, &in) != nil {
				return desktop.InvalidRequest()
			}
			return execute(ctx, r, ExecutionFromWire(in.Execution), in.CallId, in.WorkspaceId, mutationct.Remove{RelativePath: in.RelativePath, ExpectedSHA256: in.ExpectedSHA256})
		}},
		"computer.workspace.mutation.read": {Concurrent: true, Handle: func(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
			if !valid(r, "ComputerConnectorMutationRead", false) {
				return desktop.InvalidRequest()
			}
			var in wire.ComputerConnectorMutationRead
			if json.Unmarshal(r.Body, &in) != nil {
				return desktop.InvalidRequest()
			}
			execution := ExecutionFromWire(in.Execution)
			if err := m.Check(ctx, execution); err != nil {
				return mutationOutcome(nil, err)
			}
			out, err := mutationct.ConnectorObserve(m.Connector().Observe(ctx, mutationsvc.ObserveQuery{Slot: slot, OperationID: in.OperationId,
				Request: mutationsvc.ConnectorObservation{WorkspaceID: in.WorkspaceId, RelativePath: in.RelativePath}}))
			if err != nil {
				return mutationOutcome(nil, err)
			}
			result, err := MutationResult(slot, in.CallId, in.OperationId, in.WorkspaceId, in.RelativePath, nil, out)
			return mutationOutcome(result, err)
		}},
	}
}
