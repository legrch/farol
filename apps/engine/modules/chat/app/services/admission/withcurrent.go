package admission

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// WithCurrentCommand carries the one callback that reads the current binding.
type WithCurrentCommand struct{ Inspect func(*TaskBinding) error }

type WithCurrentResult struct{}

// WithCurrent is a synchronous, no-IO guard. The inspect callback must be pure,
// non-reentrant and complete under the owner's gate, including final disclosure.
func (s *Service) WithCurrent(ctx context.Context, cmd WithCurrentCommand) (*WithCurrentResult, error) {
	inspect := cmd.Inspect
	if s == nil || s.owner == nil || ctx == nil || inspect == nil {
		return nil, Invalid
	}
	if ctx.Err() != nil {
		return nil, Cancelled
	}
	calls := 0
	var rejected error
	var inspected error
	err := s.owner.WithCurrent(ctx, func(current *capability.CurrentTurn) error {
		calls++
		if calls != 1 {
			rejected = Unavailable
			return rejected
		}
		if ctx.Err() != nil {
			rejected = Cancelled
			return rejected
		}
		binding, err := s.project(current)
		if err != nil {
			rejected = err
			return err
		}
		inspected = inspect(binding)
		return inspected
	})
	// Broken owner callback protocol cannot turn into a successful empty read.
	if calls != 1 {
		return nil, Unavailable
	}
	if rejected != nil {
		return nil, rejected
	}
	if inspected != nil {
		return nil, inspected
	}
	if err != nil {
		// Raw storage/native diagnostics cannot escape this owning boundary.
		return nil, Unavailable
	}
	if ctx.Err() != nil {
		return nil, Cancelled
	}
	return &WithCurrentResult{}, nil
}

func (s *Service) project(current *capability.CurrentTurn) (*TaskBinding, error) {
	if current == nil {
		return nil, nil
	}
	if current.Binding != s.fixed || current.Turn.Identity != identity(s.fixed) {
		return nil, Mismatch
	}
	if current.Persistence != capability.Committed {
		return nil, Unsettled
	}
	view := current.Turn
	if view.Phase == turn.Unknown || (view.HasResult && view.Result.Outcome == turn.UnknownOutcome) {
		return nil, Unsettled
	}
	switch view.Phase {
	case turn.Admitted, turn.Pending, turn.Running, turn.AwaitingOwner:
		if view.HasResult {
			return nil, Invalid
		}
		// These phases restrict a real admission; they never create one from
		// provider status. The injected live owner is the source of membership.
	case turn.ResultReady, turn.Delivered, turn.Cancelled:
		if !view.HasResult {
			return nil, Invalid
		}
		return nil, nil
	default:
		return nil, Invalid
	}
	return &TaskBinding{OwnerID: s.fixed.OwnerID, SessionID: s.fixed.SessionID,
		TaskID: s.fixed.TaskID, TaskEpoch: s.fixed.TaskEpoch,
		ParticipantID: s.fixed.ParticipantID, TurnID: s.fixed.TurnID}, nil
}
