package handoff

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
)

// owner adapts the handoff service to the terminal recorder.
type owner struct{ service *Service }

func (o owner) ObserveTerminal(ctx context.Context, terminal handoff.Terminal, confirm func(context.Context) error) error {
	observer := observerFor(o.service, confirm)
	observer.host = true
	_, err := observer.ObserveTerminal(ctx, ObserveTerminalCommand{Terminal: terminal})
	return err
}

var _ capability.HandoffRecorder = owner{}
