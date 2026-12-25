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
	// RecheckParent verifies trusted initiating-chat authority; caller IDs alone
	// never authorize delivery to another root task.
	RecheckParent(context.Context, task.Parent) error
}

// Delivery addresses the initiating parent's exact thread/turn. A provider final
// result is not this acknowledgement. Unknown delivery cannot be re-sent.
type Delivery interface {
	Send(context.Context, task.Parent, string, task.Reference, string) (task.Receipt, error)
}
