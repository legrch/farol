package session

import (
	"context"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

const (
	sourceIDInvalid   = Code("CONTEXT_SOURCE_ID_INVALID")
	sourceIDMismatch  = Code("CONTEXT_SOURCE_ID_MISMATCH")
	summaryIDInvalid  = Code("CONTEXT_SUMMARY_ID_INVALID")
	summaryIDMismatch = Code("CONTEXT_SUMMARY_ID_MISMATCH")
)

// Source reads the original history of an operation, or false when there is
// none.
func (s *Repo) Source(ctx context.Context, p repoport.TraceParams) (session.Original, bool, error) {
	if err := begin(ctx); err != nil {
		return session.Original{}, false, err
	}
	return s.original(p.Binding, p.OperationID)
}

func (s *Repo) original(binding session.Binding, operationID string) (session.Original, bool, error) {
	if !session.Named(operationID) {
		return session.Original{}, false, refused(sourceIDInvalid)
	}
	original, found, err := s.originalFile(Keyed(s.layout.Originals(binding), operationID), binding)
	if err == nil && found && original.OperationID != operationID {
		return session.Original{}, false, refused(sourceIDMismatch)
	}
	return original, found, err
}

func (s *Repo) originalFile(path string, binding session.Binding) (session.Original, bool, error) {
	return record(s, path, s.limits.OriginalClass(), func(value any) (session.Original, error) {
		return DecodeOriginal(value, binding)
	})
}

// Summary reads the content kept for an operation, or false when there is none.
func (s *Repo) Summary(ctx context.Context, p repoport.TraceParams) (Summary, bool, error) {
	if err := begin(ctx); err != nil {
		return Summary{}, false, err
	}
	if !session.Named(p.OperationID) {
		return Summary{}, false, refused(summaryIDInvalid)
	}
	summary, found, err := s.summary(Keyed(s.layout.Summaries(p.Binding), p.OperationID), p.Binding)
	if err == nil && found && summary.OperationID != p.OperationID {
		return Summary{}, false, refused(summaryIDMismatch)
	}
	return summary, found, err
}

func (s *Repo) summary(path string, binding session.Binding) (Summary, bool, error) {
	return record(s, path, s.limits.SummaryClass(), func(value any) (Summary, error) {
		return DecodeSummary(value, binding, s.limits.Content)
	})
}

// DeleteSummary removes the kept content of an operation.
func (s *Repo) DeleteSummary(ctx context.Context, p repoport.TraceParams) error {
	if err := begin(ctx); err != nil {
		return err
	}
	if !session.Named(p.OperationID) {
		return refused(summaryIDInvalid)
	}
	defer s.owner(p.Binding)()
	return s.remove(Keyed(s.layout.Summaries(p.Binding), p.OperationID))
}
