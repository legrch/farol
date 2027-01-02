package custody

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// Change makes the key change the owner asks for by itself, which first takes
// the reservation. Once the fence is begun it runs to its end whatever becomes
// of the caller.
func (c *Capability) Change(ctx context.Context, request capabilityport.ChangeParams) capabilityport.KeyAnswer {
	ctx = context.WithoutCancel(ctx)
	// Input is refused before anything is asked, as the desktop parses it first.
	if !connector.ValidTunnelID(request.TunnelID) || request.Key != nil && !request.Key.Valid() {
		return c.answered(ctx, c.refused(ctx, codeInput))
	}
	reservation := c.deps.Authority.ReserveKeyChange(ctx)
	if reservation.Release == nil {
		return c.answered(ctx, c.passed(ctx, reservation.Recorded))
	}
	defer reservation.Release()
	c.turn.Lock()
	defer c.turn.Unlock()
	return c.answered(ctx, c.configure(ctx, nil, request.Named, request.Recovery, request.TunnelID, request.Key))
}
