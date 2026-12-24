package registry

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/registry"
)

type DrainCommand struct{}

type DrainResult struct {
	Revision uint64
	// Running are the tasks whose work has not ended: running, with a turn in
	// flight or with a running Agent.
	Running []Task
}

// Drain stops new admissions, turns and edits for the rest of the process. The
// results of work already started are still taken. It answers once the running
// save has ended.
func (s *Service) Drain(context.Context, DrainCommand) (*DrainResult, error) {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	if !s.opened {
		return nil, ErrUnavailable
	}
	s.draining = true
	state := view(s.state)
	result := &DrainResult{Revision: state.Revision, Running: []Task{}}
	for _, task := range state.Tasks {
		if task.Lifecycle == registry.Running || task.TurnInFlight ||
			(task.Agent.Presence == registry.Reported && task.Agent.Phase == registry.AgentRunning) {
			result.Running = append(result.Running, task)
		}
	}
	return result, nil
}
