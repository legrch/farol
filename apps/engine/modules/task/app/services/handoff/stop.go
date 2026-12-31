package handoff

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// StopCommand names the turn to stop in DispatchID.
type StopCommand struct {
	OperationID, TaskID, DispatchID string
	// DeadlineMillis is until when its caller waits, in Unix milliseconds. The run
	// bounds the whole call by it.
	DeadlineMillis string
}

// StopResult is three facts. Requested: the stop is in the journal, and ends the
// control of the turn for good. The receipt is known: Codex took it. Ended: the
// turn was seen to have ended, which a turn may also do by itself.
type StopResult struct {
	TaskID           string
	Requested, Ended bool
	Receipt          task.Receipt
}

// Stop asks Codex once to interrupt the named turn, then looks whether it ended.
func (call oneCall) Stop(ctx context.Context, c StopCommand) (*StopResult, error) {
	s := call.s
	if _, err := s.change(ctx, call.by, capability.HandoffEffect{Action: task.Cancel, OperationID: c.OperationID, TaskID: c.TaskID, DispatchID: c.DispatchID}, s.stop); err != nil {
		return nil, err
	}
	// From here on a withheld answer must not read as a refusal.
	grant, err := s.d.Access.Enter(ctx, call.by)
	if err != nil {
		return nil, task.ErrUnknown
	}
	if _, _, err := s.latest(ctx, grant, c.TaskID); err != nil {
		return nil, task.ErrUnknown
	}
	// The look may have settled the stop too.
	stop, err := s.d.Observation.Operation(ctx, grant, c.OperationID)
	if err != nil {
		return nil, task.ErrUnknown
	}
	stopped, err := s.d.Observation.Operation(ctx, grant, c.DispatchID)
	if err != nil || s.d.Access.Disclose(ctx, call.by, grant) != nil {
		return nil, task.ErrUnknown
	}
	return &StopResult{TaskID: c.TaskID, Requested: true, Ended: stopped.Receipt.Lifecycle.Terminal(), Receipt: stop.Receipt}, nil
}

// Stop ends work, so it may still be sent while the run retires.
func (c *Connector) Stop(ctx context.Context, d StopCommand) (*StopResult, error) {
	return changed(ctx, c, d.DeadlineMillis, task.Cancel, func(ctx context.Context, calls calls) (*StopResult, error) {
		return calls.Stop(ctx, d)
	})
}

// A read-only slot sees the journal. Only a controller holding the turnstile
// may settle a pending operation or refresh a running turn.
func (s *Service) latest(ctx context.Context, grant *capability.HandoffGrant, taskID string) (*repo.Snapshot, bool, error) {
	var release func()
	if grant.Control {
		release = s.d.Lifetime.TryHold(ctx)
		if release != nil {
			defer release()
		}
	}
	found, err := s.d.Observation.Find(ctx, grant, taskID)
	if err != nil {
		return nil, false, err
	}
	if release == nil {
		return found, found.Pending == "" && found.Task.Lifecycle != task.Running, nil
	}
	return s.d.Observation.Refresh(ctx, grant, found)
}

// OwnerStop names the turn to stop. OperationID is a new one for every press.
type OwnerStop struct {
	OperationID, TaskID, DispatchID string
	// DeadlineMillis is that of StopCommand.
	DeadlineMillis string
}

// Stop is always admitted: it needs no grant, lease or switch. It is Service.Stop
// over the owner's way, so Codex is asked once per OperationID. Where that way does
// not pass, the one that proves only Codex and the turn is taken. An error says
// that nothing of this stop is stored or sent only when it is neither
// task.ErrUnknown nor capability.ErrHandoffHeld: without a way, or with a task that
// cannot be stopped.
func (o *ownerCalls) Stop(ctx context.Context, c OwnerStop) (*StopResult, error) {
	if !task.ID(c.OperationID) || !task.ID(c.TaskID) || !task.ID(c.DispatchID) {
		return nil, task.ErrInvalid
	}
	found, err := o.d.Journal.Read(ctx, c.TaskID)
	if err != nil {
		return nil, task.ErrUnknown
	}
	if found == nil || !o.owns(found.Task) {
		return nil, task.ErrNotFound
	}
	out, err := o.stop(ctx, c, way{o.ways.Owner, found.Task.Binding})
	if unproven(err) && ctx.Err() == nil {
		// The journal is asked first again, so what was stored is only told.
		again, failed := o.stop(ctx, c, way{o.ways.Stopping, found.Task.Binding})
		if failed == nil || errors.Is(failed, capability.ErrHandoffHeld) {
			// Held: between the two ways another call took this very stop, and may send it.
			out, err = again, failed
		}
	}
	if err != nil && !errors.Is(err, task.ErrConflict) && !errors.Is(err, capability.ErrHandoffHeld) && o.stored(ctx, c) {
		// An earlier call stored this stop, and it may have been sent.
		return nil, task.ErrUnknown
	}
	return out, err
}

// Stop is bounded by its deadline; nothing else of it can end.
func (d *Desktop) Stop(ctx context.Context, c OwnerStop) (*StopResult, error) {
	bounded, cancel, err := d.run.bounded(ctx, c.DeadlineMillis)
	if err != nil {
		return nil, err
	}
	defer cancel()
	return own(d.run, true, func(owned ownedTasks) (*StopResult, error) { return owned.Stop(bounded, c) })
}

// stop admits a stop of a turn that is known and runs. A message or an earlier
// stop whose outcome is unknown does not hold it back once the turn is seen to
// run: once this stop is stored that one is never known, and never sent again. A
// stop that is refused before leaves it to be learned. Without an unknown one no
// observation is needed, for Codex itself looks at the turn.
func (s *Service) stop(ctx context.Context, grant *capability.HandoffGrant, effect *capability.HandoffEffect) (none capability.HandoffScope, err error) {
	found, err := s.d.Observation.Find(ctx, grant, effect.TaskID)
	if err != nil {
		return none, err
	}
	observed := false
	if found.Pending != "" {
		if found, observed, err = s.d.Observation.Refresh(ctx, grant, found); err != nil {
			return none, task.ErrUnavailable // Nothing of this stop is stored.
		}
	}
	if err := s.allowed(ctx, grant, found, effect); err != nil {
		return none, err
	}
	if found.Pending != "" && !observed {
		return none, task.ErrUnavailable
	}
	effect.Expected, effect.Replaces = found.Task.Reference, found.Pending
	return capability.HandoffScope{Grant: grant, Turn: found.Task.Admission.Binding.Current()}, nil
}

func (o *ownerCalls) stop(ctx context.Context, c OwnerStop, over way) (*StopResult, error) {
	by := capability.HandoffParty{Caller: owner, Project: over.project, Grants: over}
	return forCaller(&Service{d: o.d}, by).Stop(ctx, StopCommand{OperationID: c.OperationID, TaskID: c.TaskID, DispatchID: c.DispatchID})
}

// unproven says that a stop may have failed for what its way proves beyond Codex
// and the turn. The other errors are of the request itself. A refused state may be
// the route's own; the turn's is refused the same over any way.
func unproven(err error) bool {
	if err == nil {
		return false
	}
	for _, own := range []error{task.ErrInvalid, task.ErrNotFound, task.ErrConflict, task.ErrDispatch, capability.ErrHandoffHeld} {
		if errors.Is(err, own) {
			return false
		}
	}
	return true
}

// stored says that the journal has this stop, or cannot say that it has not.
func (o *ownerCalls) stored(ctx context.Context, c OwnerStop) bool {
	op, err := o.d.Journal.Lookup(context.WithoutCancel(ctx), c.OperationID)
	return err != nil || op != nil && op.Intent.Action == task.Cancel && op.Intent.TaskID == c.TaskID
}

// way is the grant the service's stop asks for, read for one binding.
type way struct {
	ask     func(context.Context, task.Binding) (*capability.HandoffGrant, error)
	binding task.Binding
}

// The local owner's stop remains bound to the task just read from the journal.
func (w way) project(_ context.Context, q publication.AgentProject) (bool, error) {
	if q.WorkspaceID != w.binding.WorkspaceID || q.Root != w.binding.Writer.Path || q.GitCommonDirectory != w.binding.Writer.GitCommonDirectory {
		return false, task.ErrUnavailable
	}
	return true, nil
}

func (w way) Current(ctx context.Context) (*capability.HandoffGrant, error) {
	return w.ask(ctx, w.binding)
}
