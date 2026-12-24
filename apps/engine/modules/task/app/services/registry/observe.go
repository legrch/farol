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
	// AgentStart starts an Agent; Agent replaces what is known of one.
	AgentStart, Agent *registry.AgentSummary
	Context           *registry.ContextSummary
}

type ObserveResult struct{ Change }

// Observe records a fact. Only the start of an Agent is new work: it takes the
// lease, and a drained service refuses it.
func (s *Service) Observe(ctx context.Context, cmd ObserveCommand) (*ObserveResult, error) {
	start := cmd.AgentStart != nil
	next, err := s.apply(ctx, change{leased: start, drained: !start, transition: of(cmd.ID, cmd.TurnID, cmd.transition)})
	if err != nil {
		return nil, err
	}
	return &ObserveResult{changed(next, cmd.ID)}, nil
}

func (cmd ObserveCommand) transition(r registry.Registry) (registry.Registry, error) {
	facts := 0
	for _, set := range []bool{
		cmd.Opened != nil, cmd.Activity != nil, cmd.Conversation != nil,
		cmd.AgentStart != nil, cmd.Agent != nil, cmd.Context != nil,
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
	case cmd.AgentStart != nil:
		return r.StartAgent(cmd.ID, *cmd.AgentStart)
	case cmd.Agent != nil:
		return r.SetAgent(cmd.ID, *cmd.Agent)
	}
	return r.SetContext(cmd.ID, *cmd.Context)
}
