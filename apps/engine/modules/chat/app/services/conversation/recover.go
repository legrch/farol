package conversation

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
)

// RecoverConversationCommand names the loopback page of an end-to-end test, whose
// conversations are then canonical as ChatGPT's are; empty for none.
type RecoverConversationCommand struct {
	FixtureOrigin string
}

// RecoverConversationResult is what the start shows. Address is the retained address it
// opens, empty for the home page.
type RecoverConversationResult struct {
	conversation.Known
	Address string
	// SetAside says that a record that could never be used was set aside, by
	// this run or by one that ended before the owner was told.
	SetAside bool
}

// RecoverConversation reads what the start shows. It is asked after the ledger recovered.
func (s *Service) RecoverConversation(ctx context.Context, cmd RecoverConversationCommand) (*RecoverConversationResult, error) {
	got, err := s.parts.Saved.Recover(ctx, cmd.FixtureOrigin)
	if err != nil {
		return nil, err
	}
	return &RecoverConversationResult{
		Known:    got.Known,
		Address:  got.Address,
		SetAside: got.SetAside,
	}, nil
}
