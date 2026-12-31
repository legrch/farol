package capability

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
)

// ContextRecovery is what tasks show after the recovery of their contexts.
// Restored: each shows its summary in Shown, or none. A Code: the contexts could
// not be read, and a task that shows one shows it blocked with that code.
// Neither: nothing changes.
type ContextRecovery struct {
	Restored bool
	Code     string
	Shown    map[string]conversation.ContextSummary
}

// Contexts is what is kept of the tasks' conversations.
type Contexts interface {
	// Recover reads it, once a launch. loaded says that tasks are all of them.
	Recover(ctx context.Context, tasks []string, loaded bool) (ContextRecovery, error)
	// Delete removes what is kept of a task that is gone.
	Delete(ctx context.Context, task string) error
}
