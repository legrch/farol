package claude

import (
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/claude"
)

var _ capabilityport.ApprovalProjection = (*Capability)(nil)

// Project runs inside a Store callback, including while a writer holds the turn.
func (c *Capability) Project(raw authority.Approval) *authority.Approval {
	held := c.deps.Pointer.Load()
	if held == nil || held == retired || held.owner != raw.OwnerID ||
		held.computer != raw.ComputerID || held.generation != raw.Generation {
		return nil
	}
	narrowed, ok := claude.Approve(held.grant, raw, held.proven)
	if !ok {
		return nil
	}
	return &narrowed
}
