package route

import (
	"context"

	owner "github.com/legrch/farol/apps/engine/modules/chat/app/services/route"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// A context summary takes a thread as a turn does.

func (t *Turns) summarize(ctx context.Context, body wire.ChatRouteThread) (*envelope.Outcome, error) {
	result, err := t.service.Summarize(ctx, owner.SummarizeCommand{Thread: body.Thread})
	if err != nil {
		return refusal(err)
	}
	return answer("ChatRouteSummary", wire.ChatRouteSummary{Summary: decimal(result.Summary)})
}

func (t *Turns) summarized(ctx context.Context, body wire.ChatRouteSummarized) (*envelope.Outcome, error) {
	_, err := t.service.Summarized(ctx, owner.SummarizedCommand{Thread: body.Thread, Summary: number[turn.SummaryID](body.Summary)})
	return done(err)
}
