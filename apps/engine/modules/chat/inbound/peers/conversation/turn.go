package conversation

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/services/lifecycle"
	turnsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/turn"
)

// Turns reaches the one registry of live turns with the Handles of the Facade. It
// keeps no turn itself.
type Turns struct{ service *turnsvc.Service }

// NewTurns reaches the registry of the turns of the Facade's Chat owner.
func NewTurns(service *turnsvc.Service) *Turns { return &Turns{service: service} }

// Retain registers a turn that was admitted through the Facade and not by the
// registry's owner. beforeSend, if any, runs ahead of its every Send there. The
// caller mints id before admission. A refused registration leaves the previous turn intact.
func (t *Turns) Retain(ctx context.Context, id string, binding Binding, live *Handle, beforeSend func(context.Context) error) error {
	_, err := turnsvc.For(t.service, live.retained(), beforeSend).Retain(ctx, turnsvc.RetainCommand{Handle: id, Binding: toBinding(binding)})
	return err
}

func (h *Handle) retained() lifecycle.Live {
	if h == nil {
		return lifecycle.Live{}
	}
	return h.current.Live()
}
