package retained

import (
	"context"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
)

// Remove forgets the conversation. The delivery of an unsettled shared
// operation is given up first, so that the next start does not take it up again.
// A profile that knows nothing of its record touches neither file. It is refused,
// and the view stands, only where neither file changed; any other removal that
// is not proven leaves the profile knowing nothing.
func (c *Capability) Remove(ctx context.Context) (*capabilityport.SavedRemoval, error) {
	held, err := c.parts.Previews.FindAndHold()
	if err != nil {
		return nil, domain.ErrPreviewBusy
	}
	defer c.parts.Previews.Release(held)
	// A preview given to Send belongs to the turn now. Its outcome is separate.
	if pending := held != nil && !held.Given; pending {
		return nil, domain.ErrPreviewPending
	}

	// Computer must be asked before the Chat gate. Check the same observation
	// under the gate, before giving up delivery or touching the record.
	observeResult, err := c.parts.Settings.Observe(ctx)
	if err != nil || observeResult.Changed == nil {
		return nil, ErrUnavailable
	}
	if observeResult.Unknown {
		return nil, domain.ErrTaskReview
	}
	c.parts.Gate.Lock()
	defer c.parts.Gate.Unlock()
	select {
	case <-observeResult.Changed:
		return nil, ErrUnavailable
	default:
	}
	if ctx.Err() != nil || !c.saved.Available {
		return nil, ErrUnavailable
	}
	dismissResult, err := c.parts.Shared.Dismiss(ctx)
	if err != nil {
		c.parts.Log.Println("saved conversation: the shared operation was not dismissed:", err)
		if failure.Of(err) == failure.Unknown {
			c.saved = conversation.Saved{}
			return nil, errUnconfirmed
		}
		return nil, ErrUnavailable
	}
	dismissed := dismissResult.Dismissed
	switch c.parts.Records.DeleteConversation(ctx) {
	case repoport.SavedConversationWritten:
		c.saved = conversation.Saved{Available: true}
		return &capabilityport.SavedRemoval{
			Known:     c.known(),
			Dismissed: dismissed,
		}, nil
	case repoport.SavedConversationRefused:
		if dismissed == "" {
			return nil, ErrUnavailable
		}
	}
	c.saved = conversation.Saved{}
	return nil, errUnconfirmed
}
