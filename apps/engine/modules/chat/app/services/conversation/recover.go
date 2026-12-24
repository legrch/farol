package conversation

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	ledgerrules "github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

// RecoverCommand names the loopback page of an end-to-end test, whose
// conversations are then canonical as ChatGPT's are; empty for none.
type RecoverCommand struct{ FixtureOrigin string }

// RecoverResult is what the start shows. Address is the retained address it
// opens, empty for the home page.
type RecoverResult struct {
	client.Known
	Address string
	// SetAside says that a record that could never be used was set aside, by
	// this run or by one that ended before the owner was told.
	SetAside bool
}

// Recover reads the record, once for this run; a repeat answers what is known
// by then. It is asked after the ledger recovered. It writes in two cases: a
// record that no run could use is set aside, and where the shared operation is
// unsettled and the record does not name it, the app ended between that task and
// its record, so the older conversation is not the current one and the record is
// saved unresolved. A record that could not be read just now or set aside, or a
// ledger that cannot be read, fails with why and leaves the profile knowing
// nothing. A start that fails after it set the record aside has written that
// much, whatever the kind of its failure says; the file keeps its untold name.
//
// Once an answer has said that a record was set aside, the desktop asks again
// when the window has it, and that repeat keeps that the owner was told. Until
// then the next run says it again.
func (s *Service) Recover(ctx context.Context, command RecoverCommand) (*RecoverResult, error) {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	if !s.recovered {
		s.recovered, s.fixtureOrigin = true, command.FixtureOrigin
		if err := s.start(ctx); err != nil {
			if s.setAside {
				s.parts.Log.Println("saved conversation: the start failed after the record was set aside:", err)
			}
			return nil, err
		}
	} else if s.said && !s.told {
		s.told = s.parts.Records.Told(ctx) == repo.SavedConversationWritten
	}
	s.said = s.setAside
	return &RecoverResult{Known: s.known(), Address: s.saved.Address(), SetAside: s.setAside}, nil
}

// start takes in the record, what a task left beside it and what an earlier run
// set aside and told nobody. The gate is held.
func (s *Service) start(ctx context.Context) error {
	record, err := s.record(ctx)
	if err != nil {
		return err
	}
	s.saved = conversation.Recover(record, s.fixtureOrigin)
	if err := s.caughtUp(ctx); err != nil {
		return err
	}
	if !s.setAside {
		// Not knowing is not worth the start: the file stays either way.
		untold, err := s.parts.Records.Untold(ctx)
		if err != nil {
			s.parts.Log.Println("saved conversation: what was set aside was not listed:", err)
		}
		s.setAside = untold
	}
	return nil
}

// record is the saved record a start goes by, nil for none. What is at the
// record's name and will never be used as one, because it holds no record, is
// not a private file of this user or names an address that is not opened, is
// set aside under a name of its own and the start has none; nothing of it is
// removed or taken as said. A failure that may pass is answered and the file
// stays. The gate is held.
func (s *Service) record(ctx context.Context) (*conversation.Record, error) {
	record, err := s.parts.Records.Load(ctx)
	if err == nil && !conversation.Recover(record, s.fixtureOrigin).Available {
		err = repo.ErrSavedConversationCorrupt
	}
	if err == nil {
		return record, nil
	}
	s.parts.Log.Println("saved conversation: not read:", err)
	if !errors.Is(err, repo.ErrSavedConversationCorrupt) && !errors.Is(err, repo.ErrSavedConversationUnsafe) {
		return nil, unread(err)
	}
	switch s.parts.Records.SetAside(ctx) {
	case repo.SavedConversationWritten:
		s.parts.Log.Println("saved conversation: the record was set aside")
		s.setAside = true
		return nil, nil
	case repo.SavedConversationRefused:
		return nil, unread(err)
	}
	return nil, ErrUnconfirmed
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
