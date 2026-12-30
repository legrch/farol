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
		return nil, Refused
	}
	// Capture's own rule, asked before the claim: a handoff it can never
	// publish must not cost the one attempt.
	if !opaque.Valid(cmd.HandoffID) {
		return nil, Invalid
	}
	r.attempted = true
	origin, err := d.Freeze(ctx)
	if err != nil {
		return nil, err
	}
	captured, err := publisherFrom(d.Owner, origin).Capture(ctx, CaptureCommand{Binding: d.Binding, HandoffID: cmd.HandoffID})
	if err != nil {
		return nil, err
	}
	r.publication = &captured.Publication
	return &PrepareResult{Publication: captured.Publication}, nil
}
