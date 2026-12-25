package connector

import (
	"context"
	"encoding/json"
	"errors"
	"sync"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	mutationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/session"
	mutationct "github.com/legrch/farol/apps/engine/modules/computer/contracts/mutation"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/contracts/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/ipc"
)

var errResultCrossed = errors.New("connector_mutation_result_crossed")

// Mutation is the connector mutation socket methods of one live slot.
type Mutation struct {
	// Connector returns the mutation operations over the root's current
	// state; it is called once per request.
	Connector func() *mutationsvc.Connector
	Slot      capability.Slot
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
func MutationResult(slot capability.Slot, call, operation, workspace, path string, input mutationct.Operation, out *mutationct.ConnectorResponse) (*wire.ComputerConnectorMutationResponse, error) {
	invalid := func() (*wire.ComputerConnectorMutationResponse, error) {
		return nil, errResultCrossed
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
		Binding:   wire.ComputerConnectorBinding{BuildId: o.BuildID, ProfileId: slot.Binding().ProfileID, BackendGeneration: o.BackendGeneration, RuntimeId: o.RuntimeID, ConnectorGeneration: envelope.Decimal(o.ConnectorGeneration)},
		Execution: wire.ComputerConnectorExecution{OwnerId: current.OwnerID, SessionId: o.SessionID, TaskId: o.TaskID, TaskEpoch: envelope.Decimal(o.TaskEpoch), ParticipantId: o.ParticipantID, TurnId: o.TurnID, Generation: envelope.Decimal(o.Generation)},
		CallId:    o.CallID, Operation: o.Operation,
	}
	var before *string
	if input != nil {
		_, kind := mutationTarget(input)
		if BindingFromWire(origin.Binding) != slot.Binding() || ExecutionFromWire(origin.Execution) != current || origin.CallId != call || origin.Operation != string(kind) || envelope.Decimal(out.ComputerGeneration) != slot.Publication().Generation {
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
	result := &wire.ComputerConnectorMutationResponse{Execution: ExecutionToWire(current), CallId: call, OperationId: operation, WorkspaceId: workspace, RelativePath: path, ComputerGeneration: envelope.Decimal(out.ComputerGeneration), Origin: origin, Phase: out.Phase, Publication: out.Publication}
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
			result.Receipt = &wire.ComputerMutationReceipt{Operation: v.Operation, RelativePath: v.RelativePath, Bytes: envelope.Decimal(v.Bytes), Replacements: v.Replacements, AfterSHA256: v.AfterSHA256}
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

func mutationOutcome(value *wire.ComputerConnectorMutationResponse, err error) (*envelope.Outcome, error) {
	if err != nil {
		var unsettled *mutationsvc.Unsettled
		if errors.As(err, &unsettled) {
			return &envelope.Outcome{Status: "unknown", Code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN"}, nil
		}
		return classifiedOutcome(nil, err)
	}
	return envelope.Result(value, nil)
}

// classifiedOutcome maps one connector mutation result or error to
// its outcome. A mutation, workspace or authority failure keeps its code and
// is refused, except an unknown mutation outcome; any other error is
// returned unchanged.
func classifiedOutcome(value any, err error) (*envelope.Outcome, error) {
	if err == nil {
		return envelope.Result(value, nil)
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
	return &envelope.Outcome{Status: status, Code: code}, nil
}

// Methods is the write, edit, remove and mutation read methods.
func (m Mutation) Methods() map[string]envelope.Method {
	if m.Connector == nil || m.Slot == nil || m.Check == nil {
		return nil
	}
	slot := m.Slot
	execute := func(ctx context.Context, r envelope.Request, current domain.Execution, call, workspace string, op mutationct.Operation) (*envelope.Outcome, error) {
		if err := m.Check(ctx, current); err != nil {
			return mutationOutcome(nil, err)
		}
		var command mutationsvc.ConnectorCommand
		mutationct.FillConnectorCommand(&command, mutationct.ConnectorRequest{WorkspaceID: workspace, Operation: op})
		out, err := mutationct.ConnectorMutate(m.Connector().Mutate(ctx, mutationsvc.MutateCommand{Slot: slot, OperationID: r.OperationID, CallID: call,
			Request: command}))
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
	valid := func(r envelope.Request, name string, effect bool) bool {
		return (r.OperationID != "") == effect && len(r.Body) <= 512*1024 && ipc.ValidateJSON(r.Body) == nil && wire.Validate(name, r.Body) == nil
	}
	return map[string]envelope.Method{
		"computer.workspace.write": {Concurrent: true, Handle: func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
			if !valid(r, "ComputerConnectorWrite", true) {
				return envelope.InvalidRequest()
			}
			var in wire.ComputerConnectorWrite
			if json.Unmarshal(r.Body, &in) != nil {
				return envelope.InvalidRequest()
			}
			return execute(ctx, r, ExecutionFromWire(in.Execution), in.CallId, in.WorkspaceId, mutationct.Write{RelativePath: in.RelativePath, Content: in.Content, ExpectedSHA256: in.ExpectedSHA256})
		}},
		"computer.workspace.edit": {Concurrent: true, Handle: func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
			if !valid(r, "ComputerConnectorEdit", true) {
				return envelope.InvalidRequest()
			}
			var in wire.ComputerConnectorEdit
			if json.Unmarshal(r.Body, &in) != nil || len(in.Edits) == 0 || len(in.Edits) > 256 {
				return envelope.InvalidRequest()
			}
			edits := make([]mutationct.TextEdit, len(in.Edits))
			for i, v := range in.Edits {
				edits[i] = mutationct.TextEdit{OldText: v.OldText, NewText: v.NewText}
			}
			return execute(ctx, r, ExecutionFromWire(in.Execution), in.CallId, in.WorkspaceId, mutationct.Edit{RelativePath: in.RelativePath, ExpectedSHA256: in.ExpectedSHA256, Edits: edits})
		}},
		"computer.workspace.remove": {Concurrent: true, Handle: func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
			if !valid(r, "ComputerConnectorRemove", true) {
				return envelope.InvalidRequest()
			}
			var in wire.ComputerConnectorRemove
			if json.Unmarshal(r.Body, &in) != nil {
				return envelope.InvalidRequest()
			}
			return execute(ctx, r, ExecutionFromWire(in.Execution), in.CallId, in.WorkspaceId, mutationct.Remove{RelativePath: in.RelativePath, ExpectedSHA256: in.ExpectedSHA256})
		}},
		"computer.workspace.mutation.read": {Concurrent: true, Handle: func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
			if !valid(r, "ComputerConnectorMutationRead", false) {
				return envelope.InvalidRequest()
			}
			var in wire.ComputerConnectorMutationRead
			if json.Unmarshal(r.Body, &in) != nil {
				return envelope.InvalidRequest()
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

// Records is the root's composed mutation owner: the connector's recovery
// ledger and the ledger views its operations use.
type Records interface {
	repo.ConnectorLedger
	Mutations() (repo.Ledger[*mutationsvc.Attempt], error)
	Processes() (repo.Ledger[*processsvc.Attempt], error)
}

// Writer is that owner as it is now. The zero value is a composition without
// one.
type Writer struct {
	Records Records
	// Joined reports that the owner serves this connector's root.
	Joined     bool
	Repository repo.MutationRepository
	Native     store.MutableWorkspace
	Digester   client.MutationDigester
}

// WriterOf is a mutation owner as the composing root reads it: its records,
// whether it serves that root, and its write owners.
func WriterOf(records Records, joined bool, writes capability.MutationOwners) Writer {
	return Writer{Records: records, Joined: joined, Repository: writes.Repository, Native: writes.Native, Digester: writes.Digester}
}

func (c *Connector) writer() Writer {
	if c == nil || c.Writer == nil {
		return Writer{}
	}
	return c.Writer()
}

// MutationConnector is the connector mutation operations over the root's
// current state.
func (c *Connector) MutationConnector() *mutationsvc.Connector {
	return mutationsvc.NewConnector(c.mutationDependencies())
}

// mutationDependencies reads the root's current state. Without this root's
// ledger the operations refuse.
func (c *Connector) mutationDependencies() mutationsvc.ConnectorDependencies {
	d := mutationsvc.ConnectorDependencies{Valid: envelope.ValidID, Unavailable: workspacect.StoreUnavailable}
	if c == nil || c.Identify == nil {
		return d
	}
	id := c.Identify()
	d.OwnerID, d.ComputerID, d.ProfileID, d.Clock = id.OwnerID, id.ComputerID, id.ProfileID, c.Clock
	w := c.writer()
	if w.Records == nil || !w.Joined {
		return d
	}
	view, err := w.Records.Mutations()
	if err != nil {
		return d
	}
	d.Ledger, d.Gate = view, func() mutationsvc.Gate { return &sync.Mutex{} }
	d.Repository, d.Native, d.Digester = w.Repository, w.Native, w.Digester
	return d
}

// CheckMutationSlot confirms that the socket's previously selected slot is
// still the exact live connector incarnation: a current request selects neither
// an owner nor a write lease. The session service compares it under its
// admission and releases it before repository or native IO. The original
// execution/read lease rechecks authority at the existing effect/disclosure
// gates.
func (c *Connector) CheckMutationSlot(ctx context.Context, slot *Slot, current domain.Execution) error {
	var named session.SlotHandle // stays nil for a nil slot; a typed nil is not nil
	if slot != nil {
		named = slot
	}
	_, err := c.Service.ConfirmMutationSlot(ctx, session.ConfirmMutationSlotQuery{Slot: named, Execution: current})
	return err
}

func (c *Connector) mutationMethods(slot *Slot) map[string]envelope.Method {
	return Mutation{Connector: c.MutationConnector, Slot: c.SlotPort(slot),
		Check: func(ctx context.Context, current domain.Execution) error {
			return c.CheckMutationSlot(ctx, slot, current)
		}}.Methods()
}
