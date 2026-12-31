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

// Retain keeps of a finished task what its outcome asks for. An address the
// next start would not open is refused and the earlier file stays. A write that
// did not succeed, refused or unproven, leaves the profile knowing nothing.
func (s *Service) Retain(ctx context.Context, command RetainCommand) (*RetainResult, error) {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	step := s.saved.Retention(command.Outcome, command.Routed, command.Address)
	if step.Write {
		if err := s.keep(ctx, command.OperationID, step.Address); err != nil {
			return nil, err
		}
	}
	result := &RetainResult{Known: s.known()}
	result.Continuity = step.Answer
	return result, nil
}
