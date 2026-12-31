package conversation

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/lifecycle"
	domain "github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// turns is what Turns asks of the owner of the live turns.
type turns interface {
	Retain(string, domain.TurnBinding, capability.LiveConversation, func(context.Context) error) error
}

// Turns reaches the one registry of live turns with the Handles of the Facade. It
// keeps no turn itself.
type Turns struct{ service turns }

// NewTurns reaches the registry of the turns of the Facade's Chat owner.
func NewTurns(service turns) *Turns { return &Turns{service: service} }

// Retain registers a turn that was admitted through the Facade and not by the
// registry's owner. beforeSend, if any, runs ahead of its every Send there. The
// caller mints id before admission. A refused registration leaves the previous turn intact.
func (t *Turns) Retain(_ context.Context, id string, binding Binding, live *Handle, beforeSend func(context.Context) error) error {
	return t.service.Retain(id, toBinding(binding), live.retained(), beforeSend)
}

func (h *Handle) retained() lifecycle.Live {
	if h == nil {
		return lifecycle.Live{}
	}
	return h.current.Live()
}
