// Package relay maps the published Chat conversation contract to the Computer
// relay ports. It owns no admission, registry, call or receipt: each value here
// holds the one capability Chat published for it.
package relay

import (
	"github.com/legrch/farol/apps/engine/modules/chat/contracts/conversation"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
)

// Registry selects the registered turn of one handle ID. Composition supplies
// it: the Chat turn registry is not part of the Chat contract.
type Registry func(string) (conversation.Binding, *conversation.Handle, error)

// Chat selects the live turns of one registry.
type Chat struct {
	registry    Registry
	unavailable func() error
}

var _ peer.RelayChat = (*Chat)(nil)

// New takes the registry and the refusal of a turn that is no longer current.
func New(registry Registry, unavailable func() error) *Chat {
	return &Chat{registry: registry, unavailable: unavailable}
}

// Select returns the registry's refusal unchanged.
func (c *Chat) Select(id string) (peer.RelayTurn, error) {
	binding, live, err := c.registry(id)
	if err != nil {
		return nil, err
	}
	return NewTurn(binding, live, c.unavailable), nil
}

func portBinding(b conversation.Binding) peer.IntentBinding {
	return peer.IntentBinding{ProfileID: b.ProfileID, BackendGeneration: b.BackendGeneration, OwnerID: b.OwnerID, SessionID: b.SessionID, TaskID: b.TaskID, TaskEpoch: b.TaskEpoch, ParticipantID: b.ParticipantID, TurnID: b.TurnID, OperationID: b.OperationID, TurnGeneration: b.TurnGeneration}
}
