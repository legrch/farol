package client

import (
	"context"
	"errors"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

// ErrSummaryUnread: a local record of the compaction could not be read or
// removed, so nothing is concluded of it. The compaction stays as it is.
var ErrSummaryUnread = errors.New("context_summary_unread")

// ContextSummarizer says what became of the summary of a compaction that an
// earlier version asked for.
type ContextSummarizer interface {
	// Known answers what the records know of a summary: one that is kept, or
	// that none left. known is false when they cannot say.
	Known(context.Context, session.SummaryAsk) (receipt session.SummaryReceipt, known bool, err error)
	// Conclude drops what a turn left that nothing will use, its fence last,
	// before the caller gives the compaction up or retires it.
	Conclude(context.Context, session.SummaryAsk) error
}

// ContextEngine is the provider that summarized. The original history goes with
// the question.
type ContextEngine interface {
	Known(context.Context, session.SummaryAsk, session.Original) (session.SummaryReceipt, bool, error)
	Conclude(context.Context, session.SummaryAsk) error
}

// ContextClock dates a checkpoint.
type ContextClock interface{ Now() time.Time }

// ContextIDs names a new checkpoint.
type ContextIDs interface{ Checkpoint() (string, error) }

// ContextFence is the Computer connector's execution fence: no ordinary tool
// runs while one is raised.
type ContextFence interface {
	Raise(ctx context.Context, operationID, taskID string) error
	Lower(ctx context.Context, operationID string) error
}

// FencedSummary is a summary that may still be running on its page.
type FencedSummary struct{ OperationID, TaskID string }

// ContextFences is the fence as a start reconciles it: after Reconcile exactly
// the named summaries are fenced.
type ContextFences interface {
	ContextFence
	Reconcile(context.Context, []FencedSummary) error
	// Release takes down every fence of a task that is gone.
	Release(ctx context.Context, taskID string) error
	// Standing says whether any fence record stands.
	Standing(ctx context.Context) (bool, error)
}
