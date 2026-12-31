package mutation

import (
	"context"
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// MutateCommand runs one connector mutation. Requests cannot inject a slot,
// lease, owner, journal or native workspace.
type MutateCommand struct {
	OperationID, CallID string
	Request             ConnectorCommand
}

// MutateResult is the attempt's retained result.
type MutateResult struct{ Response *state.ConnectorOutcome }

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
	edit, err := folder.NewEdit(request.WorkspaceID, request.Operation)
	if err != nil {
		return nil, &Boundary{Err: err}
	}
	// Without a digester nothing can measure the request, nor run it.
	if c.d.Digester == nil {
		return nil, invalidRequest()
	}
	size, err := c.d.Digester.RequestSize(client.MutationDigestInput{WorkspaceID: edit.Workspace(), Operation: edit.Operation()})
	if err != nil || size > 512*1024 {
		return nil, invalidRequest()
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
	attempt := &Attempt{workspace: edit.Workspace(), path: edit.Path(), generation: generation}
	decision, err := c.d.Ledger.Admit(ctx, repo.LedgerAdmission[*Attempt]{OperationID: operation, Attempt: attempt,
		Decide: func(held repo.LedgerHeld[*Attempt]) ledger.Refusal {
			_, exists := held.Attempt(operation)
			return ledger.AdmitConnectorMutation(*held.State(), exists, held.Len())
		}})
	switch {
	case decision != ledger.Admitted:
		return nil, outcomeUnknown()
	}
	finish := func(engine capability.MutationAttempt, err error, settled bool) {
		repeat := engine != nil && engine.RefusedAsHeld()
		c.d.Ledger.With(func(held repo.LedgerHeld[*Attempt]) {
			attempt.engine, attempt.repeat = engine, repeat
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
	selected := state.Selection{Owner: state.Owner{OperationID: operation, OwnerID: c.d.OwnerID, ProfileID: c.d.ProfileID, ComputerID: c.d.ComputerID},
		ComputerGeneration: generation, Origin: state.ConnectorOrigin{BuildID: h.BuildID, BackendGeneration: h.BackendGeneration, RuntimeID: h.RuntimeID, ConnectorGeneration: h.ConnectorGeneration,
			SessionID: b.SessionID, TaskID: b.TaskID, TaskEpoch: b.TaskEpoch, ParticipantID: b.ParticipantID, TurnID: b.TurnID, CallID: cmd.CallID, Generation: callGeneration, Operation: edit.Kind()}}
	engine, err := c.d.Engine.Attempt(selected, lease)
	if err != nil {
		finish(nil, err, true)
		return nil, err
	}
	if err := engine.Check(ctx, edit); err != nil {
		// No mutation intent, journal write or native execution has been
		// entered. Keep the one-shot refusal without blocking ordinary clean
		// retirement.
		err = &Boundary{Err: err}
		finish(nil, err, true)
		return nil, err
	}
	out, err := engine.Execute(ctx, edit)
	if err == nil && out == nil {
		err = &Boundary{}
	} else if err != nil {
		err = &Boundary{Err: err}
	}
	finish(engine, err, settled(out, err))
	if err != nil {
		return nil, &Unsettled{Cause: err}
	}
	return &MutateResult{Response: out}, nil
}

// Attempt is one original connector mutation: its target and, once
// constructed, its engine. The ledger Gate guards it.
type Attempt struct {
	workspace, path string
	generation      uint64
	// engine is nil for an attempt that never had one.
	engine capability.MutationAttempt
	// repeat says that the journal held the operation under another binding
	// before this attempt, so the attempt retained nothing of it.
	repeat bool
}

// Earlier reports that the journal held the operation before this attempt.
func (a *Attempt) Earlier() bool { return a != nil && a.repeat }

// Workspace and Path are the attempt's target; Generation is the Computer
// generation it was admitted under.
func (a *Attempt) Workspace() string { return a.workspace }

func (a *Attempt) Path() string { return a.path }

func (a *Attempt) Generation() uint64 { return a.generation }

// Unran reports an attempt that ended without ever having an engine, so the
// journal holds nothing of it.
func (a *Attempt) Unran() bool { return a != nil && a.engine == nil }

// Engine is the attempt's engine, nil for none or a nil attempt.
func (a *Attempt) Engine() capability.MutationAttempt {
	if a == nil {
		return nil
	}
	return a.engine
}

// ConnectorCommand is one requested edit of a workspace.
type ConnectorCommand struct {
	WorkspaceID string
	Operation   state.Operation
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

func invalidRequest() error { return bounded("COMPUTER_INVALID_REQUEST", "contract") }

func outcomeUnknown() error { return bounded("WORKSPACE_MUTATION_OUTCOME_UNKNOWN", "operation-store") }

// Slotted is the operations on one live slot. It is made for one request and
// never stored: the slot is what composition serves, never what a caller names.
type Slotted struct {
	c    *Service
	slot capability.Slot
}

// For binds the slot the operations of one request run on.
func For(c *Service, slot capability.Slot) Slotted { return Slotted{c: c, slot: slot} }

func (c *Service) ready() bool {
	return c != nil && c.d.Ledger != nil && c.d.Clock != nil && c.d.Engine != nil && c.d.Valid != nil
}

// settled is a durable terminal result.
func settled(out *state.ConnectorOutcome, err error) bool {
	return err == nil && out != nil && out.Publication == "durable" && (out.Phase == "completed" || out.Phase == "failed")
}
