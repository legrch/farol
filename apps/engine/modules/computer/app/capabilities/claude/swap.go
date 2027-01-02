package claude

import (
	"context"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// replace runs under the writer's turn. The Store callback only exchanges
// immutable pointers. It never takes a Settings lock. True reports an exchange.
func (c *Capability) replace(ctx context.Context, next *Choices) bool {
	previous := c.deps.Pointer.Load()
	if previous == retired {
		return false
	}
	if previous.same(next) {
		return false
	}
	changed := false
	err := c.deps.Store.WithOwnerApproval(context.WithoutCancel(ctx), func(repoport.ApprovalStatus, *authority.Approval) error {
		changed = c.deps.Pointer.CompareAndSwap(previous, next)
		return nil
	})
	if err != nil || !changed {
		c.Retire()
		return false
	}
	return true
}
