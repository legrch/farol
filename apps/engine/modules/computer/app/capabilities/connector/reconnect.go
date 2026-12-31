package connector

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// Reconnect observes exact admission on this retained owner, never re-admission.
// It accepts no reconstructed IDs and returns an independent correlation value.
// Root retains the original issuer; this observation never constructs or renews
// one. Each operation still admits a fixed lease through current access/owner gates.
func (c *Capability) Reconnect(ctx context.Context) (*authority.Binding, error) {
	var result *authority.Binding
	err := c.withCurrent(ctx, func(b *authority.Binding) error {
		if b == nil {
			return failure()
		}
		value := *b
		result = &value
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}
