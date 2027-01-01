package route

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
)

func (s Client) Facts(ctx context.Context) (peer.RouteFacts, error) {
	facts, err := s.Contract.Facts(ctx)
	return peer.RouteFacts{Revision: facts.Revision, Settings: facts.Settings}, err
}
