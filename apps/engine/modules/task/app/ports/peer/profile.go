package peer

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// ProfileParent is asked on every call for the parent of a turn.
type ProfileParent interface {
	RecheckParent(context.Context, task.Parent) error
}
