package admission

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
)

// WithCurrent is a synchronous, no-IO guard. The inspect callback must be pure,
// non-reentrant and complete under the owner's gate, including final disclosure.
func (c *Capability) WithCurrent(ctx context.Context, inspect func(*TaskBinding) error) error {
	if c == nil || c.owner == nil || ctx == nil || inspect == nil {
		return Invalid
	}
	if ctx.Err() != nil {
		return Cancelled
	}
	calls := 0
	var rejected error
	var inspected error
	err := c.owner.WithCurrent(ctx, func(current *capabilityport.CurrentTurn) error {
		calls++
		if calls != 1 {
			rejected = Unavailable
			return rejected
		}
		if ctx.Err() != nil {
			rejected = Cancelled
			return rejected
		}
		binding, err := c.project(current)
		if err != nil {
			rejected = err
			return err
		}
		inspected = inspect(binding)
		return inspected
	})
	// Broken owner callback protocol cannot turn into a successful empty read.
	if calls != 1 {
		return Unavailable
	}
	if rejected != nil {
		return rejected
	}
	if inspected != nil {
		return inspected
	}
	if err != nil {
		// Raw storage/native diagnostics cannot escape this owning boundary.
		return Unavailable
	}
	if ctx.Err() != nil {
		return Cancelled
	}
	return nil
}

func (c *Capability) project(current *capabilityport.CurrentTurn) (*TaskBinding, error) {
	if current == nil {
		return nil, nil
	}
	if current.Binding != c.fixed || current.Turn.Identity != c.fixed.Identity() {
		return nil, Mismatch
	}
	if current.Persistence != capabilityport.Committed {
		return nil, Unsettled
	}
	// A live phase restricts a real admission; it never creates one from
	// provider status. The injected live owner is the source of membership.
	live, err := current.Turn.Live()
	switch {
	case errors.Is(err, domain.ErrTurnUnsettled):
		return nil, Unsettled
	case err != nil:
		return nil, Invalid
	case !live:
		return nil, nil
	}
	return &TaskBinding{
		OwnerID:       c.fixed.OwnerID,
		SessionID:     c.fixed.SessionID,
		TaskID:        c.fixed.TaskID,
		TaskEpoch:     c.fixed.TaskEpoch,
		ParticipantID: c.fixed.ParticipantID,
		TurnID:        c.fixed.TurnID,
	}, nil
}
