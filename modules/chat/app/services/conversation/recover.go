package conversation

import (
	"context"

	"github.com/legrch/farol/modules/chat/domain/conversation"
)

// RecoverCommand names the loopback page of an end-to-end test, whose
// conversations are then canonical as ChatGPT's are; empty for none.
type RecoverCommand struct{ FixtureOrigin string }

// RecoverResult is what the start shows. Address is the retained address it
// opens, empty for the home page.
type RecoverResult struct {
	Known
	Address string
}

// Recover reads the record, once for this run; a repeat answers what is known
// by then. It changes nothing on disk. A record that cannot be read or used
// fails with why and leaves the profile knowing nothing.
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
	}
	return &RecoverResult{Known: s.known(), Address: s.saved.Address()}, nil
}
