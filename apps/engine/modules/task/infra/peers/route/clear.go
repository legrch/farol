package route

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
)

func (s Client) Clear(ctx context.Context) (peer.RouteAnswer, error) {
	defer s.commanded(ctx)()
	return answer(s.Contract.Clear(ctx))
}
