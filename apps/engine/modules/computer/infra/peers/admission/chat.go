package admission

import (
	"context"
	"errors"

	admissionpeer "github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/admission"
	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// The private interface permits labelled contract doubles in adapter tests.
// Production construction accepts only the concrete published selected owner.
type chatCurrent interface {
	WithCurrent(context.Context, func(*admissionpeer.TaskBinding) error) error
}

type Chat struct {
	current chatCurrent
}

var _ peerport.CurrentTaskAdmission = (*Chat)(nil)

// NewChat takes the ordinary model turn's already selected owning handle.
// It neither inspects nor creates admission; request IDs cannot select a route.
func NewChat(current *admissionpeer.Server) (*Chat, error) {
	if current == nil {
		return nil, unavailable()
	}
	return &Chat{current: current}, nil
}

func (c *Chat) WithCurrent(ctx context.Context, inspect func(*authority.Binding) error) error {
	if c == nil || c.current == nil {
		return unavailable()
	}
	return inspectCurrent(ctx, inspect, func(project func(*authority.Binding) error) error {
		return c.current.WithCurrent(ctx, func(binding *admissionpeer.TaskBinding) error {
			if binding == nil {
				return project(nil)
			}
			independent := authority.Binding{
				Identity: authority.Identity{
					OwnerID:   binding.OwnerID,
					SessionID: binding.SessionID,
					TaskID:    binding.TaskID,
					TaskEpoch: binding.TaskEpoch,
				},
				ParticipantID: binding.ParticipantID,
				TurnID:        binding.TurnID,
			}
			return project(&independent)
		})
	}, chatFailure)
}

func chatFailure(err error) error {
	switch {
	case errors.Is(err, admissionpeer.Mismatch):
		return mismatch()
	case errors.Is(err, admissionpeer.Cancelled):
		return cancelled()
	}
	// Invalid, absent infrastructure, unsettled and unknown owner errors all
	// refuse under the existing Computer vocabulary, never as known absence.
	return unavailable()
}
