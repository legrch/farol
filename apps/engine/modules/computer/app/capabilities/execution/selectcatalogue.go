package execution

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// SelectCatalogue takes the one lease of a catalogue that expects a binding.
func (c *Capability) SelectCatalogue(ctx context.Context, expected authority.Binding) (*Lease, error) {
	if c == nil || c.Clock == nil {
		return nil, unavailable()
	}
	lease, err := c.admitCatalogue(ctx)
	return expect(lease, err, expected)
}
