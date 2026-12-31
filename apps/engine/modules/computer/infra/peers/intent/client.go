// Package intent maps the published Chat conversation contract to the Computer
// read intent ports. It owns no admission, grant, registry or lifecycle: each
// value here holds the one capability Chat published for it.
package intent

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/conversation"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/intent"
)

// The private interface permits labelled contract doubles in adapter tests.
// Production construction accepts only the concrete published Facade.
type facade interface {
	AdmitReadIntent(context.Context, conversation.Binding, string) (*conversation.ReadIntent, error)
	StageReadIntent(context.Context, *conversation.ReadIntent, conversation.Input, conversation.SendAuthorization) (*conversation.Handle, error)
	WithdrawReadIntent(context.Context, *conversation.ReadIntent) error
}

// Retain registers a promoted turn in the Chat registry, which composition
// supplies, under the identity its caller gives.
type Retain func(context.Context, string, conversation.Binding, *conversation.Handle, func(context.Context) error) error

// Registry is the Chat registry that keeps the exact promoted handle.
type Registry interface {
	Retain(context.Context, string, conversation.Binding, *conversation.Handle, func(context.Context) error) error
}

// Register is the Retain of turns.
func Register(turns Registry) Retain {
	return func(ctx context.Context, id string, binding conversation.Binding, live *conversation.Handle, beforeSend func(context.Context) error) error {
		return turns.Retain(ctx, id, binding, live, beforeSend)
	}
}

// Client admits previews in one Facade.
type Client struct {
	facade facade
	retain Retain
	gate   func() conversation.AccountGate
}

var _ peer.IntentChat = (*Client)(nil)

// New takes the Facade that admits, promotes and follows up. retain may be nil
// for a Facade that only admits; gate opens each account owner's serialization.
func New(f *conversation.Server, retain Retain, gate func() conversation.AccountGate) *Client {
	return &Client{facade: f, retain: retain, gate: gate}
}

// Admit admits one bare preview.
func (c *Client) Admit(ctx context.Context, binding intent.Binding, digest string) (peer.IntentOwner, error) {
	b := chatBinding(binding)
	actual, err := c.facade.AdmitReadIntent(ctx, b, digest)
	if err != nil || actual == nil {
		return nil, err
	}
	return &owner{chat: c, actual: actual, binding: b}, nil
}

func chatBinding(b intent.Binding) conversation.Binding {
	return conversation.Binding{ProfileID: b.ProfileID, BackendGeneration: b.BackendGeneration, OwnerID: b.OwnerID, SessionID: b.SessionID, TaskID: b.TaskID, TaskEpoch: b.TaskEpoch, ParticipantID: b.ParticipantID, TurnID: b.TurnID, OperationID: b.OperationID, TurnGeneration: b.TurnGeneration}
}

func portBinding(b conversation.Binding) intent.Binding {
	return intent.Binding{ProfileID: b.ProfileID, BackendGeneration: b.BackendGeneration, OwnerID: b.OwnerID, SessionID: b.SessionID, TaskID: b.TaskID, TaskEpoch: b.TaskEpoch, ParticipantID: b.ParticipantID, TurnID: b.TurnID, OperationID: b.OperationID, TurnGeneration: b.TurnGeneration}
}
