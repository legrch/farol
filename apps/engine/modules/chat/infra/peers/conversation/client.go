// Package conversation asks Computer about this profile's ChatGPT setup.
package conversation

import (
	"context"
	"errors"

	peerport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	conversationpeer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/conversation"
)

type contract interface {
	Ready(context.Context) bool
	Observe(context.Context, conversationpeer.ObserveRequest) (*conversationpeer.ObserveResponse, error)
}

type Client struct {
	computer contract
}

var _ peerport.ConversationSettings = (*Client)(nil)

var errMissing = errors.New("missing ChatGPT outcome")

func New(owner *conversationpeer.Server) *Client {
	return &Client{computer: owner}
}

func (p *Client) Observe(ctx context.Context) (*peerport.ObserveResult, error) {
	got, err := p.computer.Observe(ctx, conversationpeer.ObserveRequest{})
	if err != nil {
		return nil, err
	}
	if got == nil || got.Changed == nil {
		return nil, errMissing
	}
	return &peerport.ObserveResult{
		Unknown: got.OutcomeUnknown,
		Changed: got.Changed,
	}, nil
}
