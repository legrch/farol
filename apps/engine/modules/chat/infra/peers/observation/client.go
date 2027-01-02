// Package observation asks Computer to save a retained page result.
package observation

import (
	"context"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	peerport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	observationpeer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/observation"
)

type contract interface {
	Save(context.Context, observationpeer.Request) (*observationpeer.Response, error)
}

type Client struct {
	computer contract
}

func New(owner *observationpeer.Server) *Client {
	return &Client{computer: owner}
}

func (p *Client) Save(ctx context.Context, seen peerport.Observation) error {
	answer, err := p.computer.Save(ctx, observationpeer.Request{
		State:     seen.State,
		Code:      seen.Code,
		Partition: seen.Partition,
		Updated:   seen.Updated,
	})
	if err != nil {
		return err
	}
	if answer == nil {
		return failure.New(failure.Unknown, "SETTINGS_WRITE_FAILED")
	}
	return nil
}
