package session

import (
	"context"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/repos/session/internal/disk"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/repos/session/internal/document"
)

const (
	sourceIDInvalid   = document.Code("CONTEXT_SOURCE_ID_INVALID")
	sourceIDMismatch  = document.Code("CONTEXT_SOURCE_ID_MISMATCH")
	summaryIDInvalid  = document.Code("CONTEXT_SUMMARY_ID_INVALID")
	summaryIDMismatch = document.Code("CONTEXT_SUMMARY_ID_MISMATCH")
)

// FindOriginal reads the original history of an operation.
func (s *Repo) FindOriginal(ctx context.Context, p repoport.TraceParams) (*session.Original, error) {
	if err := begin(ctx); err != nil {
		return nil, err
	}
	record, found, err := s.original(p.Binding, p.OperationID)
	if !found {
		return nil, err
	}
	return &record, err
}

func (s *Repo) original(binding session.Binding, operationID string) (session.Original, bool, error) {
	if !session.Named(operationID) {
		return session.Original{}, false, refused(sourceIDInvalid)
	}
	original, found, err := s.originalFile(disk.Keyed(s.layout.Originals(binding), operationID), binding)
	if err == nil && found && original.OperationID != operationID {
		return session.Original{}, false, refused(sourceIDMismatch)
	}
	return original, found, err
}

func (s *Repo) originalFile(path string, binding session.Binding) (session.Original, bool, error) {
	return record(s, path, s.limits.OriginalClass(), func(value any) (session.Original, error) {
		return document.DecodeOriginal(value, binding)
	})
}

// FindSummary reads the content kept for an operation.
func (s *Repo) FindSummary(ctx context.Context, p repoport.TraceParams) (*session.Summary, error) {
	if err := begin(ctx); err != nil {
		return nil, err
	}
	if !session.Named(p.OperationID) {
		return nil, refused(summaryIDInvalid)
	}
	summary, found, err := s.summary(disk.Keyed(s.layout.Summaries(p.Binding), p.OperationID), p.Binding)
	if err == nil && found && summary.OperationID != p.OperationID {
		return nil, refused(summaryIDMismatch)
	}
	if !found {
		return nil, err
	}
	return &summary, err
}

func (s *Repo) summary(path string, binding session.Binding) (session.Summary, bool, error) {
	return record(s, path, s.limits.SummaryClass(), func(value any) (session.Summary, error) {
		return document.DecodeSummary(value, binding, s.limits.Content)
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
	return s.remove(disk.Keyed(s.layout.Summaries(p.Binding), p.OperationID))
}
