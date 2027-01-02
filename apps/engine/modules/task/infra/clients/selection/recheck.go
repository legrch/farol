package selection

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Recheck checks the original snapshot before and after awaited physical Verify.
// Success proves only these current reads; Root/client final dispatch fences
// remain required across subsequent awaits. There is no provider operation here.
func (a *SelectionAuthority) Recheck(ctx context.Context, binding task.Binding) error {
	return a.recheck(ctx, binding, false)
}
