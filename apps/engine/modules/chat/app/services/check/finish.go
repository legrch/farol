package check

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/check"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

// FinishCommand says how the page of the check ended.
type FinishCommand struct {
	ID            string
	Page          check.Page
	IntentRefused bool
}

type FinishResult struct {
	Record operation.Record
	Cause  string
}

// Finish keeps the result, once. Whether the check stopped before its intent is
// what this owner knows, not what it is told. Nothing is kept over an intent that
// may be stored: the next start takes it for an unknown outcome.
func (s *Service) Finish(ctx context.Context, cmd FinishCommand) (*FinishResult, error) {
	unlock, err := s.lock(ctx)
	if err != nil {
		return nil, err
	}
	defer unlock()
	switch {
	case s.held == "" || s.held != cmd.ID:
		return nil, ErrUnavailable
	case s.doubted:
		return nil, ErrUnconfirmed
	}
	cmd.Page.IntentRefusal = s.intentCause
	if cmd.IntentRefused && s.intentCause == "" {
		// A pipe that refused the call before it left has no stored cause.
		cmd.Page.IntentRefusal = ErrUnavailable.Code()
	}
	result, cause, err := check.Judge(cmd.Page, s.intended)
	if err != nil {
		s.doubted = true
		return nil, err
	}
	record, err := s.parts.Ledger.Retain(ctx, cmd.ID, s.intended, result)
	if err != nil {
		// Refused or not, the ledger holds a check without its result.
		s.doubted = true
		return nil, err
	}
	s.held = ""
	return &FinishResult{Record: record, Cause: cause}, nil
}
