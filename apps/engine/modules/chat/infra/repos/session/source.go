package session

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

const (
	sourceIDInvalid   = Code("CONTEXT_SOURCE_ID_INVALID")
	sourceIDMismatch  = Code("CONTEXT_SOURCE_ID_MISMATCH")
	sourceConflict    = Code("CONTEXT_SOURCE_ID_CONFLICT")
	summaryIDInvalid  = Code("CONTEXT_SUMMARY_ID_INVALID")
	summaryIDMismatch = Code("CONTEXT_SUMMARY_ID_MISMATCH")
	summaryConflict   = Code("CONTEXT_SUMMARY_ID_CONFLICT")
)

// PutSource keeps the original history of an operation, once.
func (s *Store) PutSource(ctx context.Context, original session.Original) error {
	if err := begin(ctx); err != nil {
		return err
	}
	data, err := EncodeOriginal(original)
	if err != nil {
		return refused(err)
	}
	if err := s.directory(s.layout.Originals(original.Binding)); err != nil {
		return err
	}
	path := Keyed(s.layout.Originals(original.Binding), original.OperationID)
	// kept accepts the stored original only when it is spelled as this one.
	kept := func() (bool, error) {
		existing, found, err := s.originalFile(path, original.Binding)
		if err != nil || !found {
			return false, err
		}
		if string(session.Encode(originalValue(existing))) != string(session.Encode(originalValue(original))) {
			return true, refused(sourceConflict)
		}
		return true, s.settled(path)
	}
	if found, err := kept(); found || err != nil {
		return err
	}
	created, err := s.create(path, s.limits.OriginalClass(), data, nil)
	if err != nil || created {
		return err
	}
	found, err := kept()
	if err == nil && !found {
		return refused(sourceConflict)
	}
	return err
}

// Source reads the original history of an operation, or false when there is
// none.
func (s *Store) Source(ctx context.Context, binding session.Binding, operationID string) (session.Original, bool, error) {
	if err := begin(ctx); err != nil {
		return session.Original{}, false, err
	}
	return s.original(binding, operationID)
}

func (s *Store) original(binding session.Binding, operationID string) (session.Original, bool, error) {
	if !session.Named(operationID) {
		return session.Original{}, false, refused(sourceIDInvalid)
	}
	original, found, err := s.originalFile(Keyed(s.layout.Originals(binding), operationID), binding)
	if err == nil && found && original.OperationID != operationID {
		return session.Original{}, false, refused(sourceIDMismatch)
	}
	return original, found, err
}

func (s *Store) originalFile(path string, binding session.Binding) (session.Original, bool, error) {
	return record(s, path, s.limits.OriginalClass(), func(value any) (session.Original, error) {
		return DecodeOriginal(value, binding)
	})
}

// DeleteSource removes an original once nothing may still need it: not while a
// publication of its operation is unproven, nor before the operation is proven
// completed.
func (s *Store) DeleteSource(ctx context.Context, binding session.Binding, operationID string) error {
	if err := begin(ctx); err != nil {
		return err
	}
	defer s.owner(binding)()
	if !session.Named(operationID) {
		return refused(sourceIDInvalid)
	}
	_, published, err := s.intent(s.layout.Publication(binding, operationID), binding)
	if err != nil {
		return err
	}
	if published {
		observed, err := s.observe(binding, operationID)
		if err != nil {
			return err
		}
		if observed.Standing != Published {
			return refused(sourceRetained)
		}
	}
	traced, err := s.operations(binding, false)
	if err != nil {
		return err
	}
	if traced[operationID] {
		done, err := s.confirmed(binding, operationID)
		if err != nil {
			return err
		}
		if !done {
			return refused(sourceRetained)
		}
	}
	return s.remove(Keyed(s.layout.Originals(binding), operationID))
}

// PutSummary keeps the validated content of an operation until its checkpoint.
func (s *Store) PutSummary(ctx context.Context, summary Summary) error {
	if err := begin(ctx); err != nil {
		return err
	}
	data, err := EncodeSummary(summary, s.limits.Content)
	if err != nil {
		return refused(err)
	}
	// What is kept is the content as validated, with its text trimmed.
	if summary.Content, err = session.ValidateContent(summary.Content.Value(), s.limits.Content); err != nil {
		return refused(err)
	}
	defer s.owner(summary.Binding)()
	if err := s.directory(s.layout.Summaries(summary.Binding)); err != nil {
		return err
	}
	path := Keyed(s.layout.Summaries(summary.Binding), summary.OperationID)
	existing, found, err := s.summary(path, summary.Binding)
	if err != nil {
		return err
	}
	if found {
		if string(session.Encode(summaryValue(existing))) != string(session.Encode(summaryValue(summary))) {
			return refused(summaryConflict)
		}
		return s.settled(path)
	}
	return s.disk.Replace(path, s.limits.SummaryClass(), data, nil)
}

// Summary reads the content kept for an operation, or false when there is none.
func (s *Store) Summary(ctx context.Context, binding session.Binding, operationID string) (Summary, bool, error) {
	if err := begin(ctx); err != nil {
		return Summary{}, false, err
	}
	if !session.Named(operationID) {
		return Summary{}, false, refused(summaryIDInvalid)
	}
	summary, found, err := s.summary(Keyed(s.layout.Summaries(binding), operationID), binding)
	if err == nil && found && summary.OperationID != operationID {
		return Summary{}, false, refused(summaryIDMismatch)
	}
	return summary, found, err
}

func (s *Store) summary(path string, binding session.Binding) (Summary, bool, error) {
	return record(s, path, s.limits.SummaryClass(), func(value any) (Summary, error) {
		return DecodeSummary(value, binding, s.limits.Content)
	})
}

// DeleteSummary removes the kept content of an operation.
func (s *Store) DeleteSummary(ctx context.Context, binding session.Binding, operationID string) error {
	if err := begin(ctx); err != nil {
		return err
	}
	if !session.Named(operationID) {
		return refused(summaryIDInvalid)
	}
	defer s.owner(binding)()
	return s.remove(Keyed(s.layout.Summaries(binding), operationID))
}
