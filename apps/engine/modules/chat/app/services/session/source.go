package session

// What a compaction asks of the outside, answered for a Codex host: the
// summaries and the retirement get the kept original, and the handoff is the
// replacement the host is about to be given.

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

const (
	sourceUnavailable = "CONTEXT_SOURCE_UNAVAILABLE"
	unresolved        = "SUMMARY_SUBMISSION_UNRESOLVED"
)

type adapter struct{ c *Continuity }

// original is the kept original of the summary asked for. found is false only
// when the store answers that there is none.
func (a adapter) original(ctx context.Context, binding session.Binding, operation string) (session.Original, bool, error) {
	return a.c.deps.Store.Source(context.WithoutCancel(ctx), binding, operation)
}

// summarize asks with the kept original. unread answers for one the store could
// not read, of which nothing is concluded.
func (a adapter) summarize(ctx context.Context, ask session.SummaryAsk,
	call func(context.Context, session.SummaryAsk, session.Original) (session.SummaryReceipt, error),
	unread func() (session.SummaryReceipt, error),
) (session.SummaryReceipt, error) {
	original, found, err := a.original(ctx, ask.Binding, ask.Request.OperationID)
	switch {
	case err != nil:
		return unread()
	case !found || original.Source != ask.Request.Source || original.SourceBoundary != ask.Request.SourceBoundary:
		return session.SummaryReceipt{Outcome: session.ReceiptBlocked, Code: sourceUnavailable}, nil
	}
	receipt, err := call(ctx, ask, original)
	switch {
	case errors.Is(err, client.ErrSummaryUnread):
		return session.SummaryReceipt{}, err
	case err != nil:
		return session.SummaryReceipt{Outcome: session.ReceiptUnknown, Code: unresolved}, nil
	}
	return receipt, nil
}

// Request is the one call that sends: before it nothing was typed.
func (a adapter) Request(ctx context.Context, ask session.SummaryAsk) (session.SummaryReceipt, error) {
	return a.summarize(ctx, ask, a.c.deps.Engine.Request, func() (session.SummaryReceipt, error) {
		return unsent(summaryStoreFailed)
	})
}

func (a adapter) Observe(ctx context.Context, ask session.SummaryAsk) (session.SummaryReceipt, error) {
	return a.summarize(ctx, ask, a.c.deps.Engine.Observe, func() (session.SummaryReceipt, error) {
		return session.SummaryReceipt{}, client.ErrSummaryUnread
	})
}

// Known asks what is known of a summary without its page. Without the kept
// original nothing is.
func (a adapter) Known(ctx context.Context, ask session.SummaryAsk) (session.SummaryReceipt, bool, error) {
	original, found, err := a.original(ctx, ask.Binding, ask.Request.OperationID)
	switch {
	case err != nil:
		return session.SummaryReceipt{}, false, client.ErrSummaryUnread
	case !found || original.Source != ask.Request.Source || original.SourceBoundary != ask.Request.SourceBoundary:
		return session.SummaryReceipt{}, false, nil
	}
	return a.c.deps.Engine.Known(ctx, ask, original)
}

func (a adapter) Conclude(ctx context.Context, ask session.SummaryAsk) error {
	return a.c.deps.Engine.Conclude(ctx, ask)
}

func (a adapter) Retire(ctx context.Context, ask session.RetirementAsk) (session.Receipt, error) {
	original, found, err := a.original(ctx, ask.Binding, ask.OperationID)
	switch {
	case err != nil:
		return session.Receipt{}, client.ErrSummaryUnread
	case !found:
		return session.Receipt{Outcome: session.ReceiptBlocked, Code: sourceUnavailable}, nil
	}
	return a.c.deps.Engine.Retire(ctx, ask, original)
}

// Preflight builds the replacement the host will be given, and keeps it for the
// call that asked.
func (a adapter) Preflight(_ context.Context, checkpoint session.Envelope) (session.Receipt, error) {
	a.c.deps.Gate.Lock()
	request, ok := a.c.requests[checkpoint.OperationID]
	a.c.deps.Gate.Unlock()
	if !ok {
		// No request waits for this checkpoint: nothing is decided about it.
		return session.Receipt{}, client.ErrAskLost
	}
	handoff := a.c.build(request, checkpoint)
	a.c.deps.Gate.Lock()
	a.c.preflights[checkpoint.OperationID] = handoff
	a.c.deps.Gate.Unlock()
	if handoff.unheard {
		return session.Receipt{}, client.ErrAskLost
	}
	if handoff.refusal != "" {
		return session.Receipt{Outcome: session.ReceiptBlocked, Code: handoff.refusal}, nil
	}
	return session.Receipt{Outcome: session.ReceiptReady}, nil
}

// Offer sends nothing: the host takes the replacement as the answer to its own
// request.
func (a adapter) Offer(context.Context, session.Envelope) (session.Receipt, error) {
	return session.Receipt{Outcome: session.ReceiptAwaiting}, nil
}

func (a adapter) Reconcile(_ context.Context, checkpoint session.Envelope) (session.Receipt, error) {
	a.c.deps.Gate.Lock()
	defer a.c.deps.Gate.Unlock()
	if reference := a.c.confirmations[checkpoint.CheckpointID]; reference != "" {
		return session.Receipt{Outcome: session.ReceiptConfirmed, HostContextRef: reference}, nil
	}
	return session.Receipt{Outcome: session.ReceiptAwaiting}, nil
}
