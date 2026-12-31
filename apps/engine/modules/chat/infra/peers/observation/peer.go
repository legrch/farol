// Package observation asks Computer to save a retained page result.
package observation

import (
	"context"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/observation"
)

type contract interface {
	Save(context.Context, observation.Request) (*observation.Response, error)
}

type Peer struct{ computer contract }

func New(owner *observation.Contract) *Peer {
	return &Peer{computer: owner}
}

func (p *Peer) Save(ctx context.Context, seen peer.Observation) error {
	answer, err := p.computer.Save(ctx, observation.Request{
		State: seen.State, Code: seen.Code, Partition: seen.Partition, Updated: seen.Updated,
	})
	if err != nil {
		return err
	}
	if answer == nil {
		return failure.New(failure.Unknown, "SETTINGS_WRITE_FAILED")
	}
	return nil
}
