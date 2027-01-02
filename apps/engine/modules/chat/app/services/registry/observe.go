package registry

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
)

// ObserveTaskCommand is one fact about a task, reported by whoever saw it: exactly
// one of the fields after TurnID is set.
type ObserveTaskCommand struct {
	ID     string
	TurnID string
	// Opened: the task's window loaded, or failed to.
	Opened   *bool
	Activity *conversation.Activity
	// Conversation is where the conversation is, empty for none. The caller sends
	// only an address its own URL parser accepted: the domain's rule is looser.
	Conversation *string
	Context      *conversation.ContextSummary
}

type ObserveTaskResult struct {
	Change
}

// ObserveTask records a fact. None is new work: it takes no lease, and a drained
// service still records it.
func (s *Service) ObserveTask(ctx context.Context, cmd ObserveTaskCommand) (*ObserveTaskResult, error) {
	next, err := s.apply(ctx, change{
		drained:    true,
		transition: of(cmd.ID, cmd.TurnID, cmd.transition),
	})
	if err != nil {
		return nil, err
	}
	return &ObserveTaskResult{changed(next, cmd.ID)}, nil
}

func (cmd ObserveTaskCommand) transition(r conversation.Registry) (conversation.Registry, error) {
	facts := 0
	for _, set := range []bool{
		cmd.Opened != nil, cmd.Activity != nil, cmd.Conversation != nil,
		cmd.Context != nil,
	} {
		if set {
			facts++
		}
	}
	switch {
	case facts != 1:
		return r, domain.ErrConversationValue
	case cmd.Opened != nil:
		return r.Window(cmd.ID, *cmd.Opened)
	case cmd.Activity != nil:
		return r.Observe(cmd.ID, *cmd.Activity)
	case cmd.Conversation != nil:
		return r.SetConversation(cmd.ID, *cmd.Conversation)
	}
	return r.SetContext(cmd.ID, *cmd.Context)
}
