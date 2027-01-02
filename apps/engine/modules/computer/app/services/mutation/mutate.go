package mutation

import (
	"context"
	"strconv"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// MutateWorkspaceCommand runs one connector mutation. Requests cannot inject a slot,
// lease, owner, journal or native workspace.
type MutateWorkspaceCommand struct {
	OperationID string
	CallID      string
	Request     ConnectorCommand
}

// MutateWorkspaceResult is the attempt's retained result.
type MutateWorkspaceResult struct {
	Response *mutation.ConnectorOutcome
}

// MutateWorkspace joins the current connector, its execution route, the shared
// operation ledger and the mutation engine for ONE attempt. The ledger
// admits it and the root's claim set claims its ID; any later error keeps
// that attempt consumed.
func (on Slotted) MutateWorkspace(ctx context.Context, cmd MutateWorkspaceCommand) (*MutateWorkspaceResult, error) {
	c := on.c
	engines, ready := c.ready()
	if !ready || on.slot == nil || !on.slot.Ready() || ctx == nil || ctx.Err() != nil || !identity.OperationID(cmd.OperationID) || !identity.OperationID(cmd.CallID) {
		return nil, mutation.InvalidRequest()
	}
	request := cmd.Request
	edit, err := folder.NewEdit(request.WorkspaceID, request.Operation)
	if err != nil {
		return nil, &domain.MutationBoundary{Err: err}
	}
	// Without a digester nothing can measure the request, nor run it.
	var digester clientport.MutationDigester
	if c.d.Digester != nil {
		digester = c.d.Digester.Digester()
	}
	if digester == nil {
		return nil, mutation.InvalidRequest()
	}
	size, err := digester.RequestSize(clientport.MutationDigestInput{
		WorkspaceID: edit.Workspace(),
		Operation:   edit.Operation(),
	})
	if err != nil || size > 512*1024 {
		return nil, mutation.InvalidRequest()
	}
	generation, err := strconv.ParseUint(on.slot.Publication().Generation, 10, 64)
	if err != nil || generation > mutation.MaxSafeInteger {
		return nil, mutation.InvalidRequest()
	}
	callGeneration, err := strconv.ParseUint(on.slot.Execution().Generation, 10, 64)
	if err != nil || callGeneration > mutation.MaxSafeInteger {
		return nil, mutation.InvalidRequest()
	}
	operation, id := cmd.OperationID, c.d.Identity.Identity()
	h := on.slot.Host()
	if !h.Client.Valid() {
		return nil, mutation.InvalidRequest()
	}
	attempt, err := c.d.Writes.Begin(ctx, capabilityport.WriteAttempt{
		Client:      h.Client,
		OperationID: operation,
		Workspace:   edit.Workspace(),
		Path:        edit.Path(),
		Generation:  generation,
	})
	if err != nil {
		return nil, err
	}
	lease, err := on.slot.Admit(ctx, authority.Write)
	if err != nil {
		attempt.Finish(capabilityport.WriteFinishParams{
			Engine:  nil,
			Err:     err,
			Settled: true,
		})
		return nil, err
	}
	b := lease.Binding()
	selected := mutation.Selection{
		Owner: mutation.Owner{
			OperationID: operation,
			OwnerID:     id.OwnerID,
			ProfileID:   id.ProfileID,
			ComputerID:  id.ComputerID,
		},
		ComputerGeneration: generation,
		Origin: mutation.ConnectorOrigin{
			Client:              h.Client,
			BuildID:             h.BuildID,
			BackendGeneration:   h.BackendGeneration,
			RuntimeID:           h.RuntimeID,
			ConnectorGeneration: h.ConnectorGeneration,
			SessionID:           b.SessionID,
			TaskID:              b.TaskID,
			TaskEpoch:           b.TaskEpoch,
			ParticipantID:       b.ParticipantID,
			TurnID:              b.TurnID,
			CallID:              cmd.CallID,
			Generation:          callGeneration,
			Operation:           edit.Kind(),
		},
	}
	engine, err := engines.Attempt(capabilityport.AttemptParams{
		Selected: selected,
		Lease:    lease,
	})
	if err != nil {
		attempt.Finish(capabilityport.WriteFinishParams{
			Engine:  nil,
			Err:     err,
			Settled: true,
		})
		return nil, err
	}
	if err := engine.Check(ctx, edit); err != nil {
		// No mutation intent, journal write or native execution has been
		// entered. Keep the one-shot refusal without blocking ordinary clean
		// retirement.
		err = &domain.MutationBoundary{Err: err}
		attempt.Finish(capabilityport.WriteFinishParams{
			Engine:  nil,
			Err:     err,
			Settled: true,
		})
		return nil, err
	}
	out, err := engine.Execute(ctx, edit)
	if err == nil && out == nil {
		err = &domain.MutationBoundary{}
	} else if err != nil {
		err = &domain.MutationBoundary{Err: err}
	}
	attempt.Finish(capabilityport.WriteFinishParams{
		Engine:  engine,
		Err:     err,
		Settled: settled(out, err),
	})
	if err != nil {
		return nil, &Unsettled{Cause: err}
	}
	return &MutateWorkspaceResult{Response: out}, nil
}

// ConnectorCommand is one requested edit of a workspace.
type ConnectorCommand struct {
	WorkspaceID string
	Operation   mutation.Operation
}

// Unsettled is an error after the engine was entered: it may have admitted or
// completed an effect before the error, so only its retained result can
// settle the attempt; a typed policy error alone cannot.
type Unsettled struct {
	Cause error
}

func (e *Unsettled) Error() string { return "connector_mutation_unsettled" }

func (e *Unsettled) Unwrap() error { return e.Cause }
