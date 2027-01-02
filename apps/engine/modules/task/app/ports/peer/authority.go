package peer

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Resolve must use approved saved-project/worktree routing and selected model catalogue.
// Recheck measures the same physical roots and current grant before disclosure/effects.
type Authority interface {
	Resolve(context.Context, task.Selection) (task.Binding, error)
	Recheck(context.Context, task.Binding) error
}

type Parent interface {
	Bound() bool
}
