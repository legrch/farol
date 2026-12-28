package handoff

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// StopCommand names the turn to stop in DispatchID.
type StopCommand struct {
	Caller                          capability.HandoffCaller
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
func (s *Service) Stop(ctx context.Context, c StopCommand) (*StopResult, error) {
	if _, err := s.change(ctx, c.Caller, capability.HandoffEffect{Action: task.Cancel, OperationID: c.OperationID, TaskID: c.TaskID, DispatchID: c.DispatchID}, s.stop); err != nil {
		return nil, err
	}
	// From here on a withheld answer must not read as a refusal.
	grant, err := s.enter(ctx, c.Caller)
	if err != nil {
		return nil, task.ErrUnknown
	}
	if _, _, err := s.latest(ctx, grant, c.TaskID); err != nil {
		return nil, task.ErrUnknown
	}
	// The look may have settled the stop too.
	stop, err := s.operation(ctx, grant, c.OperationID)
	if err != nil {
		return nil, task.ErrUnknown
	}
	stopped, err := s.operation(ctx, grant, c.DispatchID)
	if err != nil || s.disclose(ctx, c.Caller, grant) != nil {
		return nil, task.ErrUnknown
	}
	return &StopResult{TaskID: c.TaskID, Requested: true, Ended: stopped.Receipt.Lifecycle.Terminal(), Receipt: stop.Receipt}, nil
}

// stop admits a stop of a turn that is known and runs. A message or an earlier
// stop whose outcome is unknown does not hold it back once the turn is seen to
// run: once this stop is stored that one is never known, and never sent again. A
// stop that is refused before leaves it to be learned. Without an unknown one no
// observation is needed, for Codex itself looks at the turn.
func (s *Service) stop(ctx context.Context, grant *capability.HandoffGrant, effect *capability.HandoffEffect) (none capability.HandoffScope, err error) {
	found, err := s.find(ctx, grant, effect.TaskID)
	if err != nil {
		return none, err
	}
	observed := false
	if found.Pending != "" {
		if found, observed, err = s.refresh(ctx, grant, found); err != nil {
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
	return scope(grant, found.Task.Admission.Binding), nil
}
