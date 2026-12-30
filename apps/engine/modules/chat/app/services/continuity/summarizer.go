package continuity

// The summaries that earlier versions asked for on ChatGPT pages, as their
// records tell of them. Nothing is sent and no page is read any more. The
// execution fence of one comes down only once its turn is known to be over.

import (
	"context"

	"github.com/legrch/farol/apps/engine/kernel/domain/codec"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

// SummaryDependencies are what the summary turns need of the outside.
type SummaryDependencies struct {
	Traces repo.ContextTraces
	Fence  client.ContextFence
}

// SummaryTurns reads what became of the summary turns. It is the engine of
// continuity.
type SummaryTurns struct{ deps SummaryDependencies }

func NewSummaryTurns(deps SummaryDependencies) *SummaryTurns { return &SummaryTurns{deps: deps} }

// completedReceipt answers a kept summary. The route alias is no observed
// model or effort, so both stay null.
func completedReceipt(summary session.Summary, boundary string) session.SummaryReceipt {
	return session.SummaryReceipt{
		Outcome: session.ReceiptCompleted, ProviderOperationID: summary.ProviderOperationID,
		SourceCursor: summary.SourceCursor, Content: summary.Content.Value(),
		Summarizer: codec.Object{
			{Name: "engine", Value: "current_chatgpt"}, {Name: "provider", Value: "chatgpt-web"},
			{Name: "observedModel", Value: nil}, {Name: "observedEffort", Value: nil},
			{Name: "providerOperationId", Value: summary.ProviderOperationID},
			{Name: "sourceBoundary", Value: boundary}, {Name: "sourceCursor", Value: summary.SourceCursor},
		},
	}
}

func fits(ask session.SummaryAsk, original session.Original) bool {
	return ask.Binding == original.Binding && ask.Request.OperationID == original.OperationID &&
		ask.Request.Source == original.Source && ask.Request.SourceBoundary == original.SourceBoundary
}

// Known answers what is known of a summary: a kept one, or that none left. known
// is false when only its page could say, which nothing reads any more.
func (s *SummaryTurns) Known(ctx context.Context, ask session.SummaryAsk, original session.Original) (receipt session.SummaryReceipt, known bool, err error) {
	if !fits(ask, original) {
		return session.SummaryReceipt{}, false, nil
	}
	record := context.WithoutCancel(ctx)
	binding, operation := original.Binding, original.OperationID
	summary, stored, err := s.deps.Traces.Summary(record, binding, operation)
	switch {
	case err != nil:
		return session.SummaryReceipt{}, false, client.ErrSummaryUnread
	case stored:
		// A kept summary proves its turn over: what is left of the send goes
		// with its fence. One that cannot be removed stays for a later look.
		if s.deps.Traces.DeleteAttempt(record, binding, operation) == nil {
			s.lower(ctx, operation)
		}
		return completedReceipt(summary, original.SourceBoundary), true, nil
	}
	// The attempt was durable before anything could be typed: with none, or one
	// that was only prepared, nothing left.
	attempt, recorded, err := s.deps.Traces.Attempt(record, binding, operation)
	switch {
	case err != nil:
		return session.SummaryReceipt{}, false, client.ErrSummaryUnread
	case recorded && attempt.Phase != session.Prepared:
		return session.SummaryReceipt{}, false, nil
	}
	s.lower(ctx, operation)
	// An attempt that cannot be removed concludes nothing.
	if s.deps.Traces.DeleteAttempt(record, binding, operation) != nil {
		return session.SummaryReceipt{}, false, client.ErrSummaryUnread
	}
	return session.SummaryReceipt{Outcome: session.ReceiptNotSubmitted}, true, nil
}

// Conclude takes away what a finished turn left that nothing will use: its
// summary, its attempt, and only then its fence.
func (s *SummaryTurns) Conclude(ctx context.Context, ask session.SummaryAsk) error {
	binding, operation := ask.Binding, ask.Request.OperationID
	record := context.WithoutCancel(ctx)
	if err := s.deps.Traces.DeleteSummary(record, binding, operation); err != nil {
		return err
	}
	if err := s.deps.Traces.DeleteAttempt(record, binding, operation); err != nil {
		return err
	}
	s.lower(ctx, operation)
	return nil
}

// lower takes a fence down. One that cannot be lowered stays up: fail closed.
func (s *SummaryTurns) lower(ctx context.Context, operation string) {
	_ = s.deps.Fence.Lower(context.WithoutCancel(ctx), operation)
}

var _ client.ContextEngine = (*SummaryTurns)(nil)
