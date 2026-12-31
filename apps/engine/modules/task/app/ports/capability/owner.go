package capability

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// HandoffOwners is the way to the Codex of a stored task for its owner. It is no
// permission, for the owner needs none to stop their own task: it answers what a
// stop of a task with this binding is sent over, under See and Control whatever
// the switches say, and domain.ErrUnavailable while there is no way. Like
// HandoffGrants it is read afresh on every call.
type HandoffOwners interface {
	// It never looks for a Codex.
	Owner(context.Context, task.Binding) (*HandoffGrant, error)
	// Stopping is the way that proves the Codex, the thread and the turn, and
	// nothing of the folder, the model or the project. Its grant offers a cancel
	// alone, and its client sends nothing else that changes a task. It is for a
	// stop that Owner's way did not pass. Where nothing is remembered it looks
	// for the shared server and never starts one, so it is asked only for a stop
	// the owner pressed, once for a press and outside every lock.
	Stopping(context.Context, task.Binding) (*HandoffGrant, error)
	// Reaches says that Stopping can look for Codex where nothing is remembered.
	// It asks nothing and promises nothing of the look.
	Reaches() bool
}
