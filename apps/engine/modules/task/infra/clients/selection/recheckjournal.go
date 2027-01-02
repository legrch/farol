package selection

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// RecheckJournal guards disclosure of stored work only. A missing physical
// verifier refuses the read. A failed provider check never selects this path.
func (a *SelectionAuthority) RecheckJournal(ctx context.Context, binding task.Binding) error {
	return a.recheck(ctx, binding, true)
}
