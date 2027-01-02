package capability

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
)

// ContextRecovery is what tasks show after the recovery of their contexts.
// Restored: each shows its summary in Shown, or none. Otherwise nothing changes.
type ContextRecovery struct {
	Restored bool
	Shown    map[string]conversation.ContextSummary
}

// Contexts is what is kept of the tasks' conversations.
type Contexts interface {
	// Recovery runs once at launch. Loaded marks a complete task inventory.
	Recover(context.Context, RecoverContextParams) (ContextRecovery, error)
	// Delete removes what is kept of a task that is gone.
	Delete(ctx context.Context, task string) error
}

type RecoverContextParams struct {
	Tasks  []string
	Loaded bool
}
