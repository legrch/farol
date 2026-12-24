package capability

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// HandoffOwners is the way to the Codex of a stored task for its owner. It is no
// permission, for the owner needs none to stop their own task: it answers what a
// stop of a task with this binding is sent over, under See and Control whatever
// the switches say, and task.ErrUnavailable while there is no way. Like
// HandoffGrants it is read afresh on every call.
type HandoffOwners interface {
	Owner(context.Context, task.Binding) (*HandoffGrant, error)
}
