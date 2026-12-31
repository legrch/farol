package turn

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// The reads pass on capability.ErrBusy, after which the same read may be asked
// again.

// Read reads the result of a turn that has ended.
func (c *Capability) Read(ctx context.Context, handle string) (turn.TurnBinding, conversation.Result, error) {
	held, err := c.find(handle)
	if err != nil {
		return turn.TurnBinding{}, conversation.Result{}, err
	}
	result, err := held.live.Result(ctx)
	if err != nil {
		return turn.TurnBinding{}, conversation.Result{}, err
	}
	if result == nil || result.Binding != held.binding {
		return turn.TurnBinding{}, conversation.Result{}, domain.ErrTurnCorrelation
	}
	return held.binding, *result, nil
}
