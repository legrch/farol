package continuity

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
)

// Registry is the recovery of one launch as the tab registry uses it.
type Registry struct{ Service *Service }

// Recover shows the saved context of each live tab after the launch fence check.
func (r Registry) Recover(ctx context.Context, tasks []string, loaded bool) (client.ContextRecovery, error) {
	found, err := r.Service.Run(ctx, RunCommand{Tasks: tasks, Loaded: loaded})
	if err != nil {
		return client.ContextRecovery{}, err
	}
	out := client.ContextRecovery{Restored: found.Restored, Code: found.Code, Shown: make(map[string]conversation.ContextSummary, len(found.Views))}
	for _, shown := range found.Views {
		view := shown.View
		// A nonpositive epoch is invalid and must never wrap into a valid epoch.
		out.Shown[shown.TaskID] = conversation.ContextSummary{Presence: conversation.Reported, Epoch: uint64(max(view.Epoch, 0)),
			Phase: conversation.ContextStage(view.Phase), Source: conversation.Source(view.Source), Code: view.Code}
	}
	return out, nil
}

// Delete forgets the context after the registry proves the tab is gone.
func (r Registry) Delete(ctx context.Context, task string) error {
	_, err := r.Service.Forget(ctx, ForgetCommand{TaskID: task})
	return err
}
