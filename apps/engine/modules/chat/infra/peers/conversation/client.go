// Package conversation asks Computer about this profile's ChatGPT setup.
package conversation

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/conversation"
)

type contract interface {
	Ready(context.Context) bool
	Observe(context.Context, conversation.ObserveRequest) (*conversation.ObserveResponse, error)
}

type Client struct{ computer contract }

var _ peer.ConversationSettings = (*Client)(nil)

var errMissing = errors.New("missing ChatGPT outcome")

func New(owner *conversation.Server) *Client {
	return &Client{computer: owner}
}

func (p *Client) Observe(ctx context.Context) (bool, <-chan struct{}, error) {
	got, err := p.computer.Observe(ctx, conversation.ObserveRequest{})
	if err != nil {
		return false, nil, err
	}
	if got == nil || got.Changed == nil {
		return false, nil, errMissing
	}
	return got.OutcomeUnknown, got.Changed, nil
}
