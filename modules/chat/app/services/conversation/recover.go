package conversation

import (
	"context"

	"github.com/legrch/farol/modules/chat/app/ports/client"
	"github.com/legrch/farol/modules/chat/domain/conversation"
	ledgerrules "github.com/legrch/farol/modules/chat/domain/operation"
)

// RecoverCommand names the loopback page of an end-to-end test, whose
// conversations are then canonical as ChatGPT's are; empty for none.
type RecoverCommand struct{ FixtureOrigin string }

// RecoverResult is what the start shows. Address is the retained address it
// opens, empty for the home page.
type RecoverResult struct {
	client.Known
	Address string
}

// Recover reads the record, once for this run; a repeat answers what is known
// by then. It is asked after the ledger recovered, and writes only when the
// shared operation is unsettled and the record does not name it: the app ended
// between that task and its record, so the older conversation is not the current
// one and the record is saved unresolved. A record that cannot be read or used,
// or a ledger that cannot be read, fails with why and leaves the profile knowing
// nothing.
func (s *Service) Recover(ctx context.Context, command RecoverCommand) (*RecoverResult, error) {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	if !s.recovered {
		s.recovered, s.fixtureOrigin = true, command.FixtureOrigin
		record, err := s.parts.Records.Load(ctx)
		if err != nil {
			s.parts.Log.Println("saved conversation: not read:", err)
			return nil, unread(err)
		}
		s.saved = conversation.Recover(record, command.FixtureOrigin)
		if !s.saved.Available {
			s.parts.Log.Println("saved conversation: the retained address is not canonical")
			return nil, ErrCorrupt
		}
		if err := s.caughtUp(ctx); err != nil {
			return nil, err
		}
	}
	return &RecoverResult{Known: s.known(), Address: s.saved.Address()}, nil
}

func (s *Service) caughtUp(ctx context.Context) error {
	held, found, err := s.parts.Shared.Read(ctx)
	if err != nil {
		s.parts.Log.Println("saved conversation: the shared operation was not read:", err)
		s.saved = conversation.Saved{}
		return ErrUnavailable
	}
	if !ledgerrules.Unsettled(held, found) || s.saved.Record != nil && s.saved.Record.OperationID == held.ID {
		return nil
	}
	return s.keep(ctx, held.ID, nil)
}
