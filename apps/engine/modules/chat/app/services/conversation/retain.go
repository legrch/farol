package conversation

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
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
type RetainResult struct{ client.Known }

// Retain keeps of a finished task what its outcome asks for. An address the
// next start would not open is refused and the earlier file stays. A write that
// did not succeed, refused or unproven, leaves the profile knowing nothing.
func (s *Service) Retain(ctx context.Context, command RetainCommand) (*RetainResult, error) {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	step := s.saved.Retention(command.Outcome, command.Routed, command.Address)
	if !step.Write {
		return s.retained(step.Answer), nil
	}
	if step.Address != nil && !conversation.Canonical(*step.Address, s.fixtureOrigin) {
		s.saved = conversation.Saved{}
		return nil, ErrUnavailable
	}
	if err := s.keep(ctx, command.OperationID, step.Address); err != nil {
		return nil, err
	}
	return s.retained(step.Answer), nil
}

// keep saves the record of one operation, unresolved for a nil address. The gate
// is held. After a save that did not succeed the profile knows nothing.
func (s *Service) keep(ctx context.Context, operationID string, address *string) error {
	record, ok := conversation.NewRecord(operationID, address, s.parts.Clock.Now())
	if !ok {
		s.saved = conversation.Saved{}
		return ErrUnavailable
	}
	switch s.parts.Records.Save(ctx, record) {
	case repo.SavedConversationWritten:
		s.saved = conversation.Saved{Available: true, Record: &record}
		return nil
	case repo.SavedConversationRefused:
		s.saved = conversation.Saved{}
		return ErrUnavailable
	}
	s.saved = conversation.Saved{}
	return ErrUnconfirmed
}

func (s *Service) retained(answer conversation.View) *RetainResult {
	result := &RetainResult{Known: s.known()}
	result.Continuity = answer
	return result
}
