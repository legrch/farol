package route

import (
	"context"

	wire "github.com/legrch/farol/gen/desktop/v1"
	owner "github.com/legrch/farol/modules/chat/app/services/route"
	"github.com/legrch/farol/modules/chat/domain/turn"
	"github.com/legrch/farol/transport/desktop"
)

// A context summary takes a thread as a turn does.

func (a adapter) summarize(ctx context.Context, body wire.ChatRouteThread) (*desktop.Outcome, error) {
	result, err := a.service.Summarize(ctx, owner.SummarizeCommand{Thread: body.Thread})
	if err != nil {
		return refusal(err)
	}
	return answer("ChatRouteSummary", wire.ChatRouteSummary{Summary: decimal(result.Summary)})
}

func (a adapter) summarized(ctx context.Context, body wire.ChatRouteSummarized) (*desktop.Outcome, error) {
	_, err := a.service.Summarized(ctx, owner.SummarizedCommand{Thread: body.Thread, Summary: number[turn.SummaryID](body.Summary)})
	return done(err)
}
