package continuity

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

// adapter answers what a compaction asks of its summary, with the original that
// was kept for it.
type adapter struct{ deps ContinuityDependencies }

// Known asks what is known of a summary. Without the kept original nothing is.
func (a adapter) Known(ctx context.Context, ask session.SummaryAsk) (session.SummaryReceipt, bool, error) {
	original, found, err := a.deps.Store.Source(context.WithoutCancel(ctx), ask.Binding, ask.Request.OperationID)
	switch {
	case err != nil:
		return session.SummaryReceipt{}, false, client.ErrSummaryUnread
	case !found || original.Source != ask.Request.Source || original.SourceBoundary != ask.Request.SourceBoundary:
		return session.SummaryReceipt{}, false, nil
	}
	return a.deps.Engine.Known(ctx, ask, original)
}

func (a adapter) Conclude(ctx context.Context, ask session.SummaryAsk) error {
	return a.deps.Engine.Conclude(ctx, ask)
}
