package conversation

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
)

// RecoverCommand names the loopback page of an end-to-end test, whose
// conversations are then canonical as ChatGPT's are; empty for none.
type RecoverCommand struct {
	FixtureOrigin string
}

// RecoverResult is what the start shows. Address is the retained address it
// opens, empty for the home page.
type RecoverResult struct {
	conversation.Known
	Address string
	// SetAside says that a record that could never be used was set aside, by
	// this run or by one that ended before the owner was told.
	SetAside bool
}

// Recover reads what the start shows. It is asked after the ledger recovered.
func (s *Service) Recover(ctx context.Context, cmd RecoverCommand) (*RecoverResult, error) {
	got, err := s.parts.Saved.Recover(ctx, cmd.FixtureOrigin)
	if err != nil {
		return nil, err
	}
	return &RecoverResult{
		Known:    got.Known,
		Address:  got.Address,
		SetAside: got.SetAside,
	}, nil
}
