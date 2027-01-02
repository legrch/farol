package profile

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Evidence reads an ended turn over a client of its own: a reply too large for
// its transport must cost neither a running turn's control nor the other reads.
// The client is registered like every other, so Close ends a read in flight.
//
// One such read runs at a time, since each has its own Codex connection, and
// another is given up at once. A client that does not close keeps the place for
// the rest of the lifetime, so that such clients do not add up.
func (c *Capability) Evidence(ctx context.Context, input capabilityport.EvidenceParams) (task.TurnEvidence, error) {
	in, at := input.Scope, input.At

	if err := c.seal(ctx, &in); err != nil {
		return task.TurnEvidence{}, err
	}
	select {
	case c.evidence <- struct{}{}:
	default:
		return task.TurnEvidence{}, domain.ErrUnavailable
	}
	free := true
	defer func() {
		if free {
			<-c.evidence
		}
	}()
	// What is opened here is closed also when the call is gone.
	lasting := context.WithoutCancel(ctx)
	selected := &bound{
		scope: in.Turn,
		grant: in.Grant,
	}
	c.d.Gate.Lock()
	if c.d.Closed.Load() {
		c.d.Gate.Unlock()
		return task.TurnEvidence{}, domain.ErrUnavailable
	}
	err := selected.open(lasting, c, false)
	if err == nil {
		c.clients[selected.c] = registration{purpose: handoffEvidence}
	}
	c.d.Gate.Unlock()
	if err != nil {
		return task.TurnEvidence{}, err
	}
	client := selected.c
	// One that does not close stays registered for Close to report. What it read
	// is no less read.
	defer func() { free = c.release(lasting, client) == nil }()
	return client.Evidence(ctx, clientport.EvidenceParams{
		Binding: selected.grant.Selection.Binding(),
		At:      at,
	})
}
