package registry

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/registry"
)

// ObserveCommand is one fact about a task, reported by whoever saw it: exactly
// one of the fields after TurnID is set.
type ObserveCommand struct {
	ID, TurnID string
	// Opened: the task's window loaded, or failed to.
	Opened   *bool
	Activity *registry.Activity
	// Conversation is where the conversation is, empty for none. The caller sends
	// only an address its own URL parser accepted: the domain's rule is looser.
	Conversation *string
	// Agent replaces what is known of the Agent an earlier version gave the task.
	Agent   *registry.AgentSummary
	Context *registry.ContextSummary
}

type ObserveResult struct{ Change }

// Observe records a fact. None is new work: it takes no lease, and a drained
// service still records it.
func (s *Service) Observe(ctx context.Context, cmd ObserveCommand) (*ObserveResult, error) {
	next, err := s.apply(ctx, change{drained: true, transition: of(cmd.ID, cmd.TurnID, cmd.transition)})
	if err != nil {
		return nil, err
	}
	return &ObserveResult{changed(next, cmd.ID)}, nil
}

func (cmd ObserveCommand) transition(r registry.Registry) (registry.Registry, error) {
	facts := 0
	for _, set := range []bool{
		cmd.Opened != nil, cmd.Activity != nil, cmd.Conversation != nil,
		cmd.Agent != nil, cmd.Context != nil,
	} {
		if set {
			facts++
		}
	}
	switch {
	case facts != 1:
		return r, registry.ErrValue
	case cmd.Opened != nil:
		return r.Window(cmd.ID, *cmd.Opened)
	case cmd.Activity != nil:
		return r.Observe(cmd.ID, *cmd.Activity)
	case cmd.Conversation != nil:
		return r.SetConversation(cmd.ID, *cmd.Conversation)
	case cmd.Agent != nil:
		return r.SetAgent(cmd.ID, *cmd.Agent)
	}
	return r.SetContext(cmd.ID, *cmd.Context)
}
