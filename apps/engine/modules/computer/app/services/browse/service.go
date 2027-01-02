// Package browse owns the owner Settings listing of an approved folder under the
// publication the desktop holds.
package browse

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

// Deps are the parts of one root as it holds them when a call reads
// them.
type Deps struct {
	// Folders reads the folder under the lease.
	Folders capabilityport.DirectoryBrowser
	// Renew refreshes the current approval. It alone knows whether the root is
	// unknown.
	Renew func(context.Context) error
	// Lease takes the approval of exactly one publication.
	Lease func(context.Context, identity.Publication) (capabilityport.CurrentOwnerApproval, error)
}

// Service is the owner's listing of a folder under a publication. It creates no
// Chat or Task admission.
type Service struct {
	d Deps
}

// New returns the listing over d.
func New(d Deps) *Service {
	return &Service{d: d}
}
