// Package admission publishes inspection of one trusted selected coding task.
// This contract does not admit tasks, issue Computer grants or observe providers.
package admission

import (
	"context"
	"errors"

	admissioncap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/admission"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type Binding struct {
	OwnerID, SessionID, TaskID string
	TaskEpoch                  uint64
	ParticipantID, TurnID      string
}

type Failure struct{ Code string }

func (f *Failure) Error() string { return f.Code }

// gate is the owner's synchronous callback over its current binding.
type gate interface {
	WithCurrent(context.Context, func(*task.CurrentBinding) error) error
}

type Contract struct{ controller gate }

func New(controller gate) *Contract {
	// A nil owner must stay absent so that WithCurrent refuses it.
	if controller == (*admissioncap.Controller)(nil) {
		return &Contract{}
	}
	return &Contract{controller}
}

// WithCurrent preserves the owner's synchronous, no-IO gate through explicit
// DTO conversion. The Computer peer maps this value to its consumer-owned port.
// Computer acquires its qualified AccessRepository snapshot before entering
// this callback. inspect must perform no IO, mutation or reentrancy. A nil
// binding means absent/revoked, while a Failure means unavailable or mismatch.
// Ordinary Chat model turns are owned and selected through Chat, never here.
func (c *Contract) WithCurrent(ctx context.Context, inspect func(*Binding) error) error {
	if c == nil || c.controller == nil || inspect == nil {
		return &Failure{"TASK_UNAVAILABLE"}
	}
	calls := 0
	var inspected error
	err := c.controller.WithCurrent(ctx, func(current *task.CurrentBinding) error {
		if calls++; calls != 1 {
			return task.ErrUnavailable
		}
		var out *Binding
		if current != nil {
			out = &Binding{OwnerID: current.OwnerID, SessionID: current.SessionID, TaskID: current.TaskID,
				TaskEpoch: current.TaskEpoch, ParticipantID: current.ParticipantID, TurnID: current.TurnID}
		}
		inspected = inspect(out)
		return inspected
	})
	if err == nil {
		// Success is one completed inspection that the consumer accepted,
		// whatever the owner made of its answer.
		if calls != 1 {
			return &Failure{"TASK_UNAVAILABLE"}
		}
		return inspected
	}
	if inspected != nil && errors.Is(err, inspected) {
		return inspected
	}
	code := "TASK_UNAVAILABLE"
	if errors.Is(err, task.ErrIdentity) {
		code = "TASK_IDENTITY_MISMATCH"
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		code = "TASK_REQUEST_CANCELLED"
	}
	return &Failure{code}
}
