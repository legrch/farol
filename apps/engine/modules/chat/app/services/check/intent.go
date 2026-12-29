package check

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
)

// IntentCommand asks for the one Send, directly before the page's click.
type IntentCommand struct{ ID string }

// IntentResult permits the one Send where it is Granted.
type IntentResult struct{ Granted bool }

// Intent stores the durable mark that must precede the Send. It is granted once:
// a repeat is not, since the Send may already be on its way. The connection is
// asked for once more: where it cannot carry the check any more, or is another
// one, nothing is stored and the check ends as one that sent nothing.
func (s *Service) Intent(ctx context.Context, cmd IntentCommand) (*IntentResult, error) {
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
	case s.intended:
		return &IntentResult{}, nil
	}
	s.intentCause = ""
	over, err := s.parts.Connections.Current(ctx)
	if err != nil {
		var own *failure.Error
		if errors.As(err, &own) && own.Kind() == failure.Refused {
			s.intentCause = own.Code()
		}
		return nil, err
	}
	if over != s.over {
		s.intentCause = ErrChanged.Code()
		return nil, ErrChanged
	}
	granted, err := s.parts.Ledger.Intent(ctx, cmd.ID)
	if err != nil {
		return nil, s.failed(err)
	}
	// An intent that this call did not store is another's: nothing here knows
	// what came of it.
	s.intended, s.doubted = granted, !granted
	return &IntentResult{Granted: granted}, nil
}
