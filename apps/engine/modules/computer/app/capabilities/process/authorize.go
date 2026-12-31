package process

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// Authorize holds a full command's control to current, independent of the
// original execution: inspect runs once under it. Full covers every folder. No
// Workspace command uses this shortcut.
func (c *Capability) Authorize(ctx context.Context, current capability.ProcessReader, inspect func() error) error {
	scope, binding, deadline := current.ConnectorScope(), current.Binding(), current.Deadline()
	if binding.OwnerID != scope.OwnerID || !scope.Valid() || deadline.After(c.d.Clock().Now().Add(authority.OrdinaryExecutionLifetime)) {
		return fail("PROCESS_UNAVAILABLE", false)
	}
	guard := observationGuard{current: current, binding: binding, deadline: deadline, connector: scope, clock: c.d.Clock()}
	return guard.withAuthority(ctx, processdomain.Seal{Full: true, Write: true}, inspect)
}
