package client

import (
	"context"
	"errors"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

// Why an ask of the desktop got no answer. A port that cannot say which
// answers ErrAskLost.
var (
	// ErrAskUntaken: the desktop never took it, so it did not start.
	ErrAskUntaken = errors.New("context_desktop_untaken")
	// ErrAskLost: it may have happened.
	ErrAskLost = errors.New("context_desktop_unanswered")
)

// ErrSummaryUnread: a local record of the compaction could not be read or
// removed, so nothing is concluded of it. The compaction stays as it is and is
// asked again, without a send.
var ErrSummaryUnread = errors.New("context_summary_unread")

// ContextSummarizer asks for the summary of a compaction and observes one that
// was asked for. An error leaves open that the summary left.
type ContextSummarizer interface {
	Request(context.Context, session.SummaryAsk) (session.SummaryReceipt, error)
	// Observe never sends.
	Observe(context.Context, session.SummaryAsk) (session.SummaryReceipt, error)
	// Known answers what is known of a summary without its page: one that is
	// kept, or that none left. known is false when only the page could say.
	Known(context.Context, session.SummaryAsk) (receipt session.SummaryReceipt, known bool, err error)
	// Conclude drops what a completed turn left that nothing will use, its
	// fence last: after the caller stored that it gave nothing usable, or
	// before it gives the compaction up.
	Conclude(context.Context, session.SummaryAsk) error
}

// ContextHost hands a stored checkpoint to the host's conversation.
type ContextHost interface {
	// Preflight says whether the host can take it, without handing anything.
	Preflight(context.Context, session.Envelope) (session.Receipt, error)
	// Offer hands it over. An error leaves open that it did.
	Offer(context.Context, session.Envelope) (session.Receipt, error)
	// Reconcile says what became of an offer. It never offers.
	Reconcile(context.Context, session.Envelope) (session.Receipt, error)
}

// ContextRetirement retires the source of a finished epoch. It may be asked
// again.
type ContextRetirement interface {
	Retire(context.Context, session.RetirementAsk) (session.Receipt, error)
}

// ContextEngine is the provider that summarizes and owns the source of a
// conversation. The original history goes with each question.
type ContextEngine interface {
	Select(ctx context.Context, binding session.Binding, variant session.Variant, history []any) (session.Source, error)
	Request(context.Context, session.SummaryAsk, session.Original) (session.SummaryReceipt, error)
	Observe(context.Context, session.SummaryAsk, session.Original) (session.SummaryReceipt, error)
	Known(context.Context, session.SummaryAsk, session.Original) (session.SummaryReceipt, bool, error)
	Conclude(context.Context, session.SummaryAsk) error
	Retire(context.Context, session.RetirementAsk, session.Original) (session.Receipt, error)
}

// ContextCodec builds the replacement a host takes in place of its history.
type ContextCodec interface {
	// Build answers the replacement, or the code that refuses it, or an error
	// when it could not tell.
	Build(session.HostCompaction, session.Envelope, session.HandoffLimits) (replacement any, refusal string, err error)
}

// ContextClock dates a checkpoint.
type ContextClock interface{ Now() time.Time }

// ContextIDs names a new checkpoint.
type ContextIDs interface{ Checkpoint() (string, error) }

// PageRef names the page of one summary operation. URL is the conversation the
// call is about: the one to reopen, to send into or to detach; empty when none.
type PageRef struct {
	Binding     session.Binding
	OperationID string
	Source      session.Source
	URL         string
}

// PageView is the conversation a page shows now and the one it would return
// to; each is empty when there is none.
type PageView struct{ Current, Retained string }

// PageTurn correlates the turn of a summary on its page. URL is the
// conversation the page shows as it says so; of a completed turn, the one it
// held as the turn ended. Empty when it shows none.
type PageTurn struct{ UserID, AssistantID, URL string }

// PageState is how a summary turn ended on its page.
type PageState string

const (
	// PageNotSubmitted and PageSignedOut: the prompt certainly never left.
	PageNotSubmitted PageState = "not_submitted"
	PageSignedOut    PageState = "not_authenticated"
	PageUnknown      PageState = "outcome_unknown"
	PageCompleted    PageState = "completed"
)

// PageAnswer is what a page says of a summary turn. Output is the text of a
// completed one, and Carried the checkpoint the original history brings with
// it, as the desktop read it off the host's wire, or nil.
type PageAnswer struct {
	State   PageState
	Code    string
	Turn    PageTurn
	Output  string
	Carried any
}

// ContextPages drives the pages summaries are asked on. It decides nothing:
// every phase is recorded by its caller.
type ContextPages interface {
	// Check composes the summary prompt of an original and answers the code
	// that refuses it, or nothing. It sends nothing.
	Check(context.Context, session.Original) (string, error)
	// Open takes the page of an operation, again when it is held already, and
	// says what it shows. found is false when there is no such page.
	Open(context.Context, PageRef) (view PageView, found bool, err error)
	// Send submits the summary prompt into the conversation of the reference
	// and no other. It asks note before anything can leave, and again with what
	// correlates the turn: when note fails, nothing more is submitted, and no
	// note is granted once Send has returned.
	Send(ctx context.Context, page PageRef, original session.Original, note func(PageTurn) error) (PageAnswer, error)
	// Observe reads a turn that was sent. It never submits.
	Observe(context.Context, PageRef, session.Original, PageTurn) (PageAnswer, error)
	// Reset detaches the page from the conversation of the reference. It
	// answers false, and changes nothing, when the page shows another one.
	Reset(context.Context, PageRef) (bool, error)
	Dispose(context.Context, PageRef) error
}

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
}
