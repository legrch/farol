package retirement

import (
	"context"

	opaque "github.com/legrch/farol/apps/engine/kernel/domain/id"
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
)

type PrepareCommand struct {
	HandoffID string
}

type PrepareResult struct {
	Publication handoff.Publication
}

// Prepare claims the one attempt before the first freeze step, so no failure
// makes it available again.
func (r *Service) Prepare(ctx context.Context, cmd PrepareCommand) (*PrepareResult, error) {
	d := r.deps
	d.Gate.Lock()
	defer d.Gate.Unlock()
	if r.attempted {
		return nil, domain.ErrHandoffRefused
	}
	// Capture's own rule, asked before the claim: a handoff it can never
	// publish must not cost the one attempt.
	if !opaque.Valid(cmd.HandoffID) {
		return nil, domain.ErrHandoffInvalid
	}
	r.attempted = true
	origin, err := d.Drain.Retire(ctx)
	if err != nil {
		return nil, err
	}
	captured, err := d.Owner.Capture(ctx, capabilityport.CaptureHandoffParams{
		Binding:   d.Binding,
		HandoffID: cmd.HandoffID,
		Origin:    origin,
	})
	if err != nil {
		return nil, err
	}
	r.publication = captured
	return &PrepareResult{Publication: *captured}, nil
}
