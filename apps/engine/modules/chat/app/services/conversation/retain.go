package conversation

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
)

// RetainCommand is one finished task: how it ended, whether the page that ran
// it is still there and the address that page gave, nil for none.
type RetainCommand struct {
	OperationID string
	Outcome     conversation.Outcome
	Routed      bool
	Address     *string
}

// RetainResult is the conversation afterwards. Its Continuity is the finished
// task's answer, which is unavailable also where its page was gone.
type RetainResult struct{ conversation.Known }

// Retain keeps of a finished task what its outcome asks for.
func (s *Service) Retain(ctx context.Context, command RetainCommand) (*RetainResult, error) {
	known, err := s.parts.Saved.Retain(ctx, command.OperationID, command.Outcome, conversation.Shown{Routed: command.Routed, Address: command.Address})
	if err != nil {
		return nil, err
	}
	return &RetainResult{Known: known}, nil
}
