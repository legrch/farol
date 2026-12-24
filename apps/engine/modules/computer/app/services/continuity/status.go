package continuity

import (
	"context"

	journal "github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
)

// StatusQuery asks for the diagnostic continuity observation. It carries no
// operation identity.
type StatusQuery struct{}

// StatusResult is the diagnostic continuity observation. Matching historical
// settings bytes or a terminal certificate never constitutes current authority.
type StatusResult struct {
	Present            bool
	Restricted         bool
	CurrentQualified   bool
	EntryCount         uint32
	Delivery           string
	PendingOperationID *string
	PendingPhase       *string
}

// Status reads the protected original Go WAL. A cancelled context, a recorded
// delivery claim or more than one pending entry is ErrUnavailable; a custody
// read error passes through unchanged.
func (s *Service) Status(ctx context.Context, _ StatusQuery) (*StatusResult, error) {
	if s == nil || s.custody == nil || ctx == nil || ctx.Err() != nil {
		return nil, ErrUnavailable
	}
	state, err := s.custody.TransitionStatus(ctx)
	if err != nil {
		return nil, err
	}
	result := StatusResult{
		Present: state.Present, Restricted: state.Restricted,
		EntryCount: uint32(len(state.Journal.Entries)), Delivery: state.Delivery,
	}
	if result.Delivery != "not_recorded" {
		return nil, ErrUnavailable
	}
	for _, entry := range state.Journal.Entries {
		if !entryDischarged(entry) && entry.Phase != journal.Committed && entry.Phase != journal.Refused {
			if result.PendingOperationID != nil {
				return nil, ErrUnavailable
			}
			id, phase := entry.Request.OperationID, string(entry.Phase)
			result.PendingOperationID, result.PendingPhase = &id, &phase
		}
	}
	if !state.Restricted && state.Present {
		if err := s.custody.CurrentContinuityQualified(ctx); err == nil {
			result.CurrentQualified = true
		}
	}
	return &result, nil
}

func entryDischarged(e journal.Entry) bool { return e.DischargedBy != "" }
