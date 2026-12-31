package connector

import (
	"context"
)

// Resume replaces Publish for an owner whose launch reuses the participant an
// earlier owner of the same backend lifetime and connector generation published
// and released. It is attempted ONCE with the same gates as Publish, but writes
// nothing: the journal must read back that exact live participant. A revoked,
// missing or differently sealed participant leaves this owner unavailable.
func (c *Capability) Resume(ctx context.Context) error {
	return c.publish(ctx, true)
}
