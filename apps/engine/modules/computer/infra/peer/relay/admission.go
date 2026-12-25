package relay

import (
	"context"

	chatct "github.com/legrch/farol/apps/engine/modules/chat/contracts/admission"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/peer/admission"
)

// The private interface permits labelled contract doubles in adapter tests.
// Production construction accepts only the concrete published owner.
type chatCurrent interface {
	WithCurrent(context.Context, func(*chatct.TaskBinding) error) error
}

type current struct {
	owner       chatCurrent
	source      *chatct.Current
	unavailable func() error
}

// NewAdmission is the port view of a captured current-turn owner, nil without
// one.
func NewAdmission(actual *chatct.Current, unavailable func() error) peer.RelayAdmission {
	if actual == nil {
		return nil
	}
	return &current{owner: actual, source: actual, unavailable: unavailable}
}

// Check returns the Chat owner's own failure unchanged; a turn that is absent or
// is another one is unavailable.
func (c *current) Check(ctx context.Context, expected peer.IntentBinding) error {
	return c.owner.WithCurrent(ctx, func(v *chatct.TaskBinding) error {
		if v == nil || v.OwnerID != expected.OwnerID || v.SessionID != expected.SessionID || v.TaskID != expected.TaskID || v.TaskEpoch != expected.TaskEpoch || v.ParticipantID != expected.ParticipantID || v.TurnID != expected.TurnID {
			return c.unavailable()
		}
		return nil
	})
}

func (c *current) Guard() (peer.CurrentTaskAdmission, error) {
	guard, err := admission.NewChat(c.source)
	if err != nil {
		return nil, err
	}
	return guard, nil
}
