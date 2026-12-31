package turn

import (
	"context"

	domainconversation "github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// The reads pass on capability.ErrBusy, after which the same read may be asked
// again.

// Read reads the result of a turn that has ended.
func (c *Capability) Read(ctx context.Context, handle string) (turn.TurnBinding, domainconversation.Result, error) {
	held, err := c.find(handle)
	if err != nil {
		return turn.TurnBinding{}, domainconversation.Result{}, err
	}
	result, err := held.live.Result(ctx)
	if err != nil {
		return turn.TurnBinding{}, domainconversation.Result{}, err
	}
	if result == nil || result.Binding != held.binding {
		return turn.TurnBinding{}, domainconversation.Result{}, turn.Correlation
	}
	return held.binding, *result, nil
}
