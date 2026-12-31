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

// ConnectorCommand is one requested edit of a workspace.
type ConnectorCommand struct {
	WorkspaceID string
	Operation   state.Operation
}
