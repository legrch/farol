package client

import (
	"context"
	"time"

	"github.com/legrch/farol/modules/chat/domain/session"
)

// ContextSummarizer asks for the summary of a compaction and observes one that
// was asked for. An error leaves open that the summary left.
type ContextSummarizer interface {
	Request(context.Context, session.SummaryAsk) (session.SummaryReceipt, error)
	// Observe never sends.
	Observe(context.Context, session.SummaryAsk) (session.SummaryReceipt, error)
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
