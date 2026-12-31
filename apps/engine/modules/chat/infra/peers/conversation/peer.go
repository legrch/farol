// Package conversation asks Computer for the ChatGPT outcome of this profile.
package conversation

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	computer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/conversation"
)

type contract interface {
	Observe(context.Context, computer.ObserveRequest) (*computer.ObserveResponse, error)
}

type Peer struct{ computer contract }

var _ peer.ConversationSettings = (*Peer)(nil)

var errMissing = errors.New("missing ChatGPT outcome")

func New(owner *computer.Contract) *Peer {
	return &Peer{computer: owner}
}

func (p *Peer) Observe(ctx context.Context) (bool, <-chan struct{}, error) {
	got, err := p.computer.Observe(ctx, computer.ObserveRequest{})
	if err != nil {
		return false, nil, err
	}
	if got == nil || got.Changed == nil {
		return false, nil, errMissing
	}
	return got.OutcomeUnknown, got.Changed, nil
}
