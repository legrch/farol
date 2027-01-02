package lifecycle

import (
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// liveConversation is minted from actual admission, never from a provider URL/ID.
// Each handle captures one logical turn; Follow returns the next owned handle.
// Earlier handles continue to read their own retained result and stream.
type liveConversation struct {
	owner             *Capability
	input             conversation.Input
	target            conversation.Target
	providerID        string
	handle            *handle
	root              *liveConversation
	previous          *liveConversation
	latest            *liveConversation
	sendAuthorization capabilityport.SendAuthorization
}

var _ capabilityport.StagedTurn = (*liveConversation)(nil)

// Admission returns the original binding by value, or false without an owner.
func (c *liveConversation) Admission() (turn.TurnBinding, bool) {
	if c == nil || c.owner == nil || c.handle == nil {
		return turn.TurnBinding{}, false
	}
	return c.handle.fixed, true
}

// member checks both identities under the gate. A staged turn owns its
// admission already but has no published conversation yet.
func (c *liveConversation) member() bool {
	h := c.handle
	return h.owner == c.owner && c.owner.handles[h.fixed.OperationID] == h &&
		(h.conversation == c || h.staged != nil && h.staged.conversation == c)
}

// followable reports whether a new turn may follow c: c is the latest turn of
// its conversation, or the latest one follows c and was never queued, so nothing
// will start it. The owner's gate is held.
func (c *liveConversation) followable() bool {
	latest := c.root.latest
	if latest == c {
		return true
	}
	if latest == nil || latest.previous != c {
		return false
	}
	// nil once a queueing is published, Busy while the creator is still at it,
	// and otherwise the refusal the creator gave up with.
	refused := latest.handle.unqueued
	return refused != nil && refused != domain.ErrLifecycleBusy
}

// followSettled reads prerequisites under the owning gate. Follow keeps its
// exact known successor replay; only a new admission requires a followable
// handle.
func followSettled(h *handle, view turn.Snapshot) bool {
	return !h.observing && view.Followable() && h.output.Complete() && h.releasedRevision != 0
}

type observationKey struct{}
