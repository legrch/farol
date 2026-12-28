package mutation

import (
	"context"
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// The connector mutation operations: Mutate and Observe of the workspace
// write, edit and remove a live connector runs. Connector is their root
// type, and the operations run on a Slotted of it. The per-attempt engine is
// ConnectorService, which every attempt owns one of once it was constructed. Connector holds no state of its own:
// every attempt lives on the shared operation ledger, reached through
// repo.Ledger, and composition may build a Connector per call.

// ConnectorDependencies are the ports of the connector mutation operations.
// A missing Ledger, Clock, Gate or Valid makes every operation refuse.
type ConnectorDependencies struct {
	// Ledger is the root's operation ledger for mutation attempts. Its
	// admission claims the operation ID in the root's one claim set.
	Ledger repo.Ledger[*Attempt]
	// OwnerID, ComputerID and ProfileID are the root's identity.
	OwnerID, ComputerID, ProfileID string
	Repository                     repo.MutationRepository
	Native                         store.MutableWorkspace
	Digester                       client.MutationDigester
	Clock                          port.Clock
	// Gate returns a new, unshared Gate for one engine.
	Gate func() Gate
	// Valid accepts an operation, call or workspace identifier.
	Valid func(string) bool
	// Unavailable is the refusal of a read without a live slot.
	Unavailable func() error
}

// Connector is the connector mutation operations over one root's ledger.
type Connector struct{ d ConnectorDependencies }

// NewConnector returns the operations over d.
func NewConnector(d ConnectorDependencies) *Connector { return &Connector{d: d} }

// Attempt is one original connector mutation: its target and, once
// constructed, its engine. The ledger Gate guards it.
type Attempt struct {
	workspace, path string
	generation      uint64
	service         *ConnectorService
	// repeat says that the journal held the operation under another binding
	// before this attempt, so the attempt retained nothing of it.
	repeat bool
}

// Earlier reports that the journal held the operation before this attempt.
func (a *Attempt) Earlier() bool { return a != nil && a.repeat }

// Workspace and Path are the attempt's target; Generation is the Computer
// generation it was admitted under.
func (a *Attempt) Workspace() string  { return a.workspace }
func (a *Attempt) Path() string       { return a.path }
func (a *Attempt) Generation() uint64 { return a.generation }

// Unran reports an attempt that ended without ever having an engine, so the
// journal holds nothing of it.
func (a *Attempt) Unran() bool { return a != nil && a.service == nil }

// Service is the attempt's engine, nil for none or a nil attempt.
func (a *Attempt) Service() *ConnectorService {
	if a == nil {
		return nil
	}
	return a.service
}

// Run is the self-test run a mutation belongs to; temporary until P10.
// It never weakens ordinary connector admission.
type Run struct {
	// Workspace and OperationID are the run's workspace and scratch
	// operation.
	Workspace, OperationID string
	// Owns reports, with the ledger Gate held, whether the run owns
	// admission now.
	Owns func() bool
	// Owner is the run the ledger record keeps.
	Owner *ledger.RunToken
	// Native is the run's scratch-bound workspace, Bound whether it and the
	// request are the run's own scratch check, and Generation the Computer
	// generation its scratch was created under.
	Native     store.MutableWorkspace
	Bound      bool
	Generation uint64
}

// Unsettled is an error after the engine was entered: it may have admitted or
// completed an effect before the error, so only its retained result can
// settle the attempt; a typed policy error alone cannot.
type Unsettled struct{ Cause error }

func (e *Unsettled) Error() string { return "connector_mutation_unsettled" }
func (e *Unsettled) Unwrap() error { return e.Cause }

// Boundary marks an error the mutation contract maps at its boundary, as it
// maps the engine's own errors. Every other error passes it unchanged.
type Boundary struct{ Err error }

func (e *Boundary) Error() string {
	if e.Err == nil {
		return "connector_mutation_boundary"
	}
	return e.Err.Error()
}
func (e *Boundary) Unwrap() error { return e.Err }

func bounded(code, source string) error { return &Boundary{Err: authority.Fail(code, source)} }
func invalidRequest() error             { return bounded("COMPUTER_INVALID_REQUEST", "contract") }
func outcomeUnknown() error             { return bounded("WORKSPACE_MUTATION_OUTCOME_UNKNOWN", "operation-store") }

// Slotted is the operations on one live slot. It is made for one request and
// never stored: the slot is what composition serves, never what a caller names.
type Slotted struct {
	c    *Connector
	slot capability.Slot
}

// For binds the slot the operations of one request run on.
func For(c *Connector, slot capability.Slot) Slotted { return Slotted{c: c, slot: slot} }

// MutateCommand runs one connector mutation. Requests cannot inject a slot,
// lease, owner, journal or native workspace.
type MutateCommand struct {
	OperationID, CallID string
	Request             ConnectorCommand
	Run                 *Run
}

// MutateResult is the attempt's retained result.
type MutateResult struct{ Response *ConnectorResult }

// Answer is the mutation's result; present is false for an absent result.
func (r *MutateResult) Answer() (result *ConnectorResult, present bool) {
	if r == nil {
		return nil, false
	}
	return r.Response, true
}

// Mutate joins the current connector, its execution route, the shared
// operation ledger and the mutation engine for ONE attempt. The ledger
// admits it and the root's claim set claims its ID; any later error keeps
// that attempt consumed.
func (on Slotted) Mutate(ctx context.Context, cmd MutateCommand) (*MutateResult, error) {
	c := on.c
	if !c.ready() || on.slot == nil || !on.slot.Ready() || ctx == nil || ctx.Err() != nil || !c.d.Valid(cmd.OperationID) || !c.d.Valid(cmd.CallID) {
		return nil, invalidRequest()
	}
	request := cmd.Request
	if err := ValidateOwnerRequest(OwnerCommand{WorkspaceID: request.WorkspaceID, Operation: request.Operation}); err != nil {
		return nil, &Boundary{Err: err}
	}
	// Without a digester nothing can measure the request, nor run it.
	if c.d.Digester == nil {
		return nil, invalidRequest()
	}
	size, err := c.d.Digester.RequestSize(client.MutationDigestInput{WorkspaceID: request.WorkspaceID, Operation: convert(request.Operation)})
	if err != nil || size > 512*1024 {
		return nil, invalidRequest()
	}
	path, kind := target(request.Operation)
	native, run := c.d.Native, cmd.Run
	if run != nil {
		if !run.Bound || run.Native == nil || request.WorkspaceID != run.Workspace || path != state.ScratchPath(run.OperationID)+"/check.txt" {
			return nil, invalidRequest()
		}
		native = run.Native
	}
	generation, err := strconv.ParseUint(on.slot.Publication().Generation, 10, 64)
	if err != nil || generation > state.MaxSafeInteger {
		return nil, invalidRequest()
	}
	callGeneration, err := strconv.ParseUint(on.slot.Execution().Generation, 10, 64)
	if err != nil || callGeneration > state.MaxSafeInteger {
		return nil, invalidRequest()
	}
	operation := cmd.OperationID
	attempt := &Attempt{workspace: request.WorkspaceID, path: path, generation: generation}
	var owner *ledger.RunToken
	if run != nil {
		owner = run.Owner
	}
	decision, err := c.d.Ledger.Admit(ctx, repo.LedgerAdmission[*Attempt]{OperationID: operation, Attempt: attempt, Owner: owner,
		Decide: func(held repo.LedgerHeld[*Attempt]) ledger.Refusal {
			owns := run != nil && run.Owns() && run.Generation == generation
			staging := run != nil && !owns || held.ScratchPending() && !owns
			_, exists := held.Attempt(operation)
			return ledger.AdmitConnectorMutation(*held.State(), staging, exists, held.Len())
		}})
	switch {
	case decision == ledger.Staging:
		return nil, bounded("COMPUTER_MUTATION_IN_PROGRESS", "operation-store")
	case decision != ledger.Admitted:
		return nil, outcomeUnknown()
	}
	finish := func(service *ConnectorService, err error, settled bool) {
		repeat := service.refusedAsHeld()
		c.d.Ledger.With(func(held repo.LedgerHeld[*Attempt]) {
			attempt.service, attempt.repeat = service, repeat
			// A repeat ran nothing, so it has nothing of its own to settle.
			held.Finish(operation, ledger.Outcome{Failure: err, Settled: settled || repeat})
		})
	}
	if err != nil {
		finish(nil, err, true)
		return nil, err
	}
	lease, err := on.slot.Admit(ctx, authority.Write)
	if err != nil {
		finish(nil, err, true)
		return nil, err
	}
	b, h := lease.Binding(), on.slot.Host()
	selected := ConnectorSelection{ConnectorOwner: ConnectorOwner{OperationID: operation, OwnerID: c.d.OwnerID, ProfileID: c.d.ProfileID, ComputerID: c.d.ComputerID},
		ComputerGeneration: generation, Origin: state.ConnectorOrigin{BuildID: h.BuildID, BackendGeneration: h.BackendGeneration, RuntimeID: h.RuntimeID, ConnectorGeneration: h.ConnectorGeneration,
			SessionID: b.SessionID, TaskID: b.TaskID, TaskEpoch: b.TaskEpoch, ParticipantID: b.ParticipantID, TurnID: b.TurnID, CallID: cmd.CallID, Generation: callGeneration, Operation: kind}}
	service, err := NewForConnectorExecution(selected, lease, c.d.Repository, native, c.d.Digester, c.d.Gate(), c.d.Clock)
	if err != nil {
		finish(nil, err, true)
		return nil, err
	}
	if err := service.Check(ctx, request); err != nil {
		// No mutation intent, journal write or native execution has been
		// entered. Keep the one-shot refusal without blocking ordinary clean
		// retirement.
		err = &Boundary{Err: err}
		finish(nil, err, true)
		return nil, err
	}
	out, err := service.Execute(ctx, request)
	if err == nil && out == nil {
		err = &Boundary{}
	} else if err != nil {
		err = &Boundary{Err: err}
	}
	finish(service, err, settled(out, err))
	if err != nil {
		return nil, &Unsettled{Cause: err}
	}
	return &MutateResult{Response: out}, nil
}

func (c *Connector) ready() bool {
	return c != nil && c.d.Ledger != nil && c.d.Clock != nil && c.d.Gate != nil && c.d.Valid != nil
}

// target is the operation's relative path and kind.
func target(op Operation) (string, state.Kind) {
	switch v := op.(type) {
	case Write:
		return v.RelativePath, state.WriteKind
	case Edit:
		return v.RelativePath, state.EditKind
	case Remove:
		return v.RelativePath, state.RemoveKind
	default:
		return "", ""
	}
}

// settled is a durable terminal result.
func settled(out *ConnectorResult, err error) bool {
	return err == nil && out != nil && out.Publication == "durable" && (out.Phase == "completed" || out.Phase == "failed")
}
