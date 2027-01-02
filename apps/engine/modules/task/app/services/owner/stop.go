package owner

import (
	"context"
	"errors"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// StopHandoffCommand names the turn to stop. OperationID is a new one for every press.
type StopHandoffCommand struct {
	OperationID string
	TaskID      string
	DispatchID  string
	// DeadlineMillis is until when its caller waits, in Unix milliseconds.
	DeadlineMillis string
}

// StopHandoffResult is three facts. Requested: the stop is in the journal, and ends the
// control of the turn for good. The receipt is known: Codex took it. Ended: the
// turn was seen to have ended, which a turn may also do by itself.
type StopHandoffResult struct {
	TaskID    string
	Requested bool
	Ended     bool
	Receipt   task.Receipt
}

// StopHandoff is always admitted: it needs no grant, lease or switch. It is the stop of
// the connector over the owner's way, so Codex is asked once per OperationID.
// Where that way does not pass, the one that proves only Codex and the turn is taken. An error says
// that nothing of this stop is stored or sent only when it is neither
// domain.ErrUnknown nor capability.ErrHandoffHeld: without a way, or with a task that
// cannot be stopped.
//
// It is bounded by its deadline; nothing else of it can end.
func (s *Service) StopHandoff(ctx context.Context, cmd StopHandoffCommand) (*StopHandoffResult, error) {
	budgeted, err := s.d.Budget.Effect(ctx, cmd.DeadlineMillis)
	if err != nil {
		return nil, err
	}
	ctx, cancel := budgeted.Context, budgeted.Cancel
	defer cancel()
	parts, leave, err := s.entered(true)
	if err != nil {
		return nil, err
	}
	defer leave()
	if !task.ID(cmd.OperationID) || !task.ID(cmd.TaskID) || !task.ID(cmd.DispatchID) {
		return nil, domain.ErrInvalid
	}
	found, err := parts.Journal.FindTask(ctx, cmd.TaskID)
	if err != nil {
		return nil, domain.ErrUnknown
	}
	if found == nil || !owns(parts, found.Task) {
		return nil, domain.ErrNotFound
	}
	out, err := stop(ctx, parts, cmd, way{s.d.Ways.Owner, found.Task.Binding()})
	if unproven(err) && ctx.Err() == nil {
		// The journal is asked first again, so what was stored is only told.
		again, failed := stop(ctx, parts, cmd, way{s.reaching(ctx, found.Task.Binding()), found.Task.Binding()})
		if failed == nil || errors.Is(failed, capabilityport.ErrHandoffHeld) {
			// Held: between the two ways another call took this very stop, and may send it.
			out, err = again, failed
		}
	}
	if err != nil && !errors.Is(err, domain.ErrConflict) && !errors.Is(err, capabilityport.ErrHandoffHeld) && stored(ctx, parts, cmd) {
		// An earlier call stored this stop, and it may have been sent.
		return nil, domain.ErrUnknown
	}
	return out, err
}

func stop(ctx context.Context, parts *capabilityport.HandoffParts, cmd StopHandoffCommand, over way) (*StopHandoffResult, error) {
	by := capabilityport.HandoffParty{
		Caller:  owner,
		Project: over,
		Grants:  over,
		OwnWay:  true,
	}
	stopped, err := parts.Effects.Stop(ctx, capabilityport.StopParams{
		Party: by,
		Effect: capabilityport.HandoffEffect{
			Action:      task.Cancel,
			OperationID: cmd.OperationID,
			TaskID:      cmd.TaskID,
			DispatchID:  cmd.DispatchID,
		},
	})
	if err != nil {
		return nil, err
	}
	return &StopHandoffResult{
		TaskID:    cmd.TaskID,
		Requested: true,
		Ended:     stopped.Ended,
		Receipt:   stopped.Receipt,
	}, nil
}

// unproven says that a stop may have failed for what its way proves beyond Codex
// and the turn. The other errors are of the request itself. A refused state may be
// the route's own; the turn's is refused the same over any way.
func unproven(err error) bool {
	if err == nil {
		return false
	}
	for _, own := range []error{domain.ErrInvalid, domain.ErrNotFound, domain.ErrConflict, domain.ErrDispatch, capabilityport.ErrHandoffHeld} {
		if errors.Is(err, own) {
			return false
		}
	}
	return true
}

// stored says that the journal has this stop, or cannot say that it has not.
func stored(ctx context.Context, parts *capabilityport.HandoffParts, cmd StopHandoffCommand) bool {
	op, err := parts.Journal.FindOperation(context.WithoutCancel(ctx), cmd.OperationID)
	return err != nil || op != nil && op.Intent.Action == task.Cancel && op.Intent.TaskID == cmd.TaskID
}

// reaching asks for the way that only stops once, before the stop, for that ask
// may look for Codex. Behind the turnstile the stop is given that same grant, or
// the failure of this ask, so Codex is looked for at most once per press and
// never there. The grant's own authority refuses one that went stale meanwhile.
func (s *Service) reaching(ctx context.Context, binding task.Binding) func(context.Context, task.Binding) (*capabilityport.HandoffGrant, error) {
	grant, err := s.d.Ways.Stopping(ctx, binding)
	return func(context.Context, task.Binding) (*capabilityport.HandoffGrant, error) {
		return grant, err
	}
}

// way is the grant the service's stop asks for, read for one binding.
type way struct {
	ask     func(context.Context, task.Binding) (*capabilityport.HandoffGrant, error)
	binding task.Binding
}

// The local owner's stop remains bound to the task just read from the journal.
func (w way) AdmitProject(_ context.Context, q publication.AgentProject) (bool, error) {
	if q.WorkspaceID != w.binding.WorkspaceID || q.Root != w.binding.Writer.Path || q.GitCommonDirectory != w.binding.Writer.GitCommonDirectory {
		return false, domain.ErrUnavailable
	}
	return true, nil
}

func (w way) Current(ctx context.Context) (*capabilityport.HandoffGrant, error) {
	return w.ask(ctx, w.binding)
}
