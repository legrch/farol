package root

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// AdmitVerification admits the catalogue lease of an observation on the slot's
// route.
func (c *Capability[M]) AdmitVerification(ctx context.Context, p *Parts[M]) (capability.VerificationLease, error) {
	return p.Route.AdmitCatalogue(ctx)
}
