package route

import (
	"context"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	owner "github.com/legrch/farol/modules/chat/app/services/route"
	"github.com/legrch/farol/transport/desktop"
)

// cancelWait is how long one cancel waits for its Stop, which may take longer
// than the desktop waits for any answer, 30s. A cancel that gives up answers
// outcome_unknown and the Stop goes on: its result is written to the task, and
// another cancel of the turn joins it.
const cancelWait = 25 * time.Second

func (a adapter) cancel(ctx context.Context, body wire.ChatRouteCancel) (*desktop.Outcome, error) {
	ctx, stop := context.WithTimeout(ctx, a.cancelWait)
	defer stop()
	result, err := a.service.Cancel(ctx, owner.CancelCommand{Thread: body.Thread, Epoch: desktop.Uint(body.Epoch)})
	if err != nil {
		return refusal(err)
	}
	return answer("ChatRouteCancelled", wire.ChatRouteCancelled{Stop: string(result.Stop)})
}
