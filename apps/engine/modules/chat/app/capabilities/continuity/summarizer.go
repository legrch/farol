package continuity

// The summaries that earlier versions asked for on ChatGPT pages, as their
// records tell of them. Nothing is sent and no page is read any more. The
// execution fence of one comes down only once its turn is known to be over.

import (
	"context"
	"errors"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

// errSummaryUnread: a local record of the compaction could not be read or
// removed, so nothing is concluded of it. The compaction stays as it is.
var errSummaryUnread = errors.New("context_summary_unread")

// known asks what is known of a summary, with the original that was kept for
// it. Without the kept original nothing is.
func (c *Capability) known(ctx context.Context, ask session.SummaryAsk) (session.SummaryReceipt, bool, error) {
	original, err := c.deps.Store.FindOriginal(context.WithoutCancel(ctx), repoport.TraceParams{
		Binding:     ask.Binding,
		OperationID: ask.Request.OperationID,
	})
	switch {
	case err != nil:
		return session.SummaryReceipt{}, false, errSummaryUnread
	case original == nil || original.Source != ask.Request.Source || original.SourceBoundary != ask.Request.SourceBoundary:
		return session.SummaryReceipt{}, false, nil
	}
	return c.traced(ctx, ask, *original)
}

// traced answers what the records know of a summary: a kept one, or that none
// left. known is false when only its page could say, which nothing reads any
// more.
func (c *Capability) traced(ctx context.Context, ask session.SummaryAsk, original session.Original) (receipt session.SummaryReceipt, known bool, err error) {
	if !original.Answers(ask) {
		return session.SummaryReceipt{}, false, nil
	}
	record := context.WithoutCancel(ctx)
	binding, operation := original.Binding, original.OperationID
	summary, err := c.deps.Traces.FindSummary(record, repoport.TraceParams{
		Binding:     binding,
		OperationID: operation,
	})
	switch {
	case err != nil:
		return session.SummaryReceipt{}, false, errSummaryUnread
	case summary != nil:
		// A kept summary proves its turn over: what is left of the send goes
		// with its fence. One that cannot be removed stays for a later look.
		if c.deps.Traces.DeleteAttempt(record, repoport.TraceParams{
			Binding:     binding,
			OperationID: operation,
		}) == nil {
			c.lower(ctx, operation)
		}
		return summary.Receipt(original.SourceBoundary), true, nil
	}
	// The attempt was durable before anything could be typed: with none, or one
	// that was only prepared, nothing left.
	attempt, err := c.deps.Traces.FindAttempt(record, repoport.TraceParams{
		Binding:     binding,
		OperationID: operation,
	})
	switch {
	case err != nil:
		return session.SummaryReceipt{}, false, errSummaryUnread
	case attempt != nil && attempt.Phase != session.Prepared:
		return session.SummaryReceipt{}, false, nil
	}
	c.lower(ctx, operation)
	// An attempt that cannot be removed concludes nothing.
	if c.deps.Traces.DeleteAttempt(record, repoport.TraceParams{
		Binding:     binding,
		OperationID: operation,
	}) != nil {
		return session.SummaryReceipt{}, false, errSummaryUnread
	}
	return session.SummaryReceipt{Outcome: session.ReceiptNotSubmitted}, true, nil
}

// concludeSummary takes away what a finished turn left that nothing will use: its
// summary, its attempt, and only then its fence.
func (c *Capability) concludeSummary(ctx context.Context, ask session.SummaryAsk) error {
	binding, operation := ask.Binding, ask.Request.OperationID
	record := context.WithoutCancel(ctx)
	if err := c.deps.Traces.DeleteSummary(record, repoport.TraceParams{
		Binding:     binding,
		OperationID: operation,
	}); err != nil {
		return err
	}
	if err := c.deps.Traces.DeleteAttempt(record, repoport.TraceParams{
		Binding:     binding,
		OperationID: operation,
	}); err != nil {
		return err
	}
	c.lower(ctx, operation)
	return nil
}
