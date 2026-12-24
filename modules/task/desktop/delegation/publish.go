package delegation

import "github.com/legrch/farol/transport/desktop"

// Published are the Task methods a connector's socket may serve. A caller of a
// task effect must be able to find the project and the task, and to settle a
// lost answer by reading instead of repeating the effect.
func Published() desktop.Published {
	reads := []string{"task.handoff.catalogue", "task.handoff.list", "task.handoff.status", "task.handoff.result", "task.handoff.operation"}
	return desktop.Published{
		SelectedReadMethod:       nil,
		"task.handoff.catalogue": nil, "task.handoff.list": nil, "task.handoff.status": nil, "task.handoff.result": nil, "task.handoff.operation": nil,
		"task.handoff.create": reads, "task.handoff.message": reads,
		"task.handoff.continue": reads, "task.handoff.stop": reads,
	}
}
