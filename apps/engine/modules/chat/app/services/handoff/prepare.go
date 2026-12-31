package handoff

import (
	"context"

	opaque "github.com/legrch/farol/apps/engine/kernel/domain/id"
	domainhandoff "github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
)

type PrepareCommand struct{ HandoffID string }

type PrepareResult struct{ Publication domainhandoff.Publication }

// Prepare claims the one attempt before the first freeze step, so no failure
// makes it available again.
func (r *Retirement) Prepare(ctx context.Context, cmd PrepareCommand) (*PrepareResult, error) {
	d := r.deps
	d.Gate.Lock()
	defer d.Gate.Unlock()
	if r.attempted {
		return nil, domainhandoff.Refused
	}
	// Capture's own rule, asked before the claim: a handoff it can never
	// publish must not cost the one attempt.
	if !opaque.Valid(cmd.HandoffID) {
		return nil, domainhandoff.Invalid
	}
	r.attempted = true
	origin, err := d.Freeze(ctx)
	if err != nil {
		return nil, err
	}
	captured, err := d.Owner.Capture(ctx, d.Binding, cmd.HandoffID, origin)
	if err != nil {
		return nil, err
	}
	r.publication = captured
	return &PrepareResult{Publication: *captured}, nil
}
