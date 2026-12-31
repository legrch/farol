package retained

import (
	"context"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/read"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/task"
)

// Remove forgets the conversation. The delivery of an unsettled shared
// operation is given up first, so that the next start does not take it up again.
// A profile that knows nothing of its record touches neither file. It is refused,
// and the view stands, only where neither file changed; any other removal that
// is not proven leaves the profile knowing nothing.
func (c *Capability) Remove(ctx context.Context) (*capability.SavedRemoval, error) {
	held, err := c.parts.Previews.Take()
	if err != nil {
		return nil, read.ErrBusy
	}
	defer c.parts.Previews.Release(held)
	// A preview given to Send belongs to the turn now. Its outcome is separate.
	if pending := held != nil && !held.Given; pending {
		return nil, read.ErrPending
	}

	// Computer must be asked before the Chat gate. Check the same observation
	// under the gate, before giving up delivery or touching the record.
	unknown, changed, err := c.parts.Settings.Observe(ctx)
	if err != nil || changed == nil {
		return nil, ErrUnavailable
	}
	if unknown {
		return nil, task.ErrReview
	}
	c.parts.Gate.Lock()
	defer c.parts.Gate.Unlock()
	select {
	case <-changed:
		return nil, ErrUnavailable
	default:
	}
	if ctx.Err() != nil || !c.saved.Available {
		return nil, ErrUnavailable
	}
	_, dismissed, err := c.parts.Shared.Dismiss(ctx)
	if err != nil {
		c.parts.Log.Println("saved conversation: the shared operation was not dismissed:", err)
		if failure.Of(err) == failure.Unknown {
			c.saved = conversation.Saved{}
			return nil, errUnconfirmed
		}
		return nil, ErrUnavailable
	}
	switch c.parts.Records.Clear(ctx) {
	case repo.SavedConversationWritten:
		c.saved = conversation.Saved{Available: true}
		return &capability.SavedRemoval{Known: c.known(), Dismissed: dismissed}, nil
	case repo.SavedConversationRefused:
		if dismissed == "" {
			return nil, ErrUnavailable
		}
	}
	c.saved = conversation.Saved{}
	return nil, errUnconfirmed
}
