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
	Context      *registry.ContextSummary
}

type ObserveResult struct{ Change }

// Observe records a fact. None is new work: it takes no lease, and a drained
// service still records it.
func (s *Service) Observe(ctx context.Context, cmd ObserveCommand) (*ObserveResult, error) {
	if cmd.Context != nil {
		if cmd.Opened != nil || cmd.Activity != nil || cmd.Conversation != nil {
			return nil, registry.ErrValue
		}
		next, err := s.apply(ctx, change{id: cmd.ID, drained: true, transition: of(cmd.ID, cmd.TurnID, func(r registry.Registry) (registry.Registry, error) { return r.SetContext(cmd.ID, *cmd.Context) })})
		if err != nil {
			return nil, err
		}
		return &ObserveResult{changed(next, cmd.ID)}, nil
	}
	var fact registry.Report
	switch {
	case cmd.Opened != nil && cmd.Activity == nil && cmd.Conversation == nil:
		fact = registry.Report{Kind: registry.Window, Value: "failed"}
		if *cmd.Opened {
			fact.Value = "opened"
		}
	case cmd.Activity != nil && cmd.Opened == nil && cmd.Conversation == nil:
		fact = registry.Report{Kind: registry.PageActivity, Value: string(*cmd.Activity)}
	case cmd.Conversation != nil && cmd.Activity == nil && cmd.Opened == nil:
		fact = registry.Report{Kind: registry.Conversation, Value: *cmd.Conversation}
	default:
		return nil, registry.ErrValue
	}
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	if err := s.admitted(change{drained: true}); err != nil {
		return nil, err
	}
	result, err := s.report(ctx, registry.Ticket{TaskID: cmd.ID, TurnID: cmd.TurnID}, fact)
	if err != nil {
		return nil, err
	}
	return &ObserveResult{result}, nil
}
