// Package browse owns the owner Settings listing of an approved folder under the
// publication the desktop holds.
package browse

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
)

// Dependencies are the parts of one root as it holds them when a call reads
// them.
type Dependencies struct {
	// Folders reads the folder under the lease.
	Folders capability.DirectoryBrowser
	// Renew refreshes the current approval. It alone knows whether the root is
	// unknown.
	Renew func(context.Context) error
	// Lease takes the approval of exactly one publication.
	Lease func(context.Context, wire.Publication) (capability.CurrentOwnerApproval, error)
}

// Service is the owner's listing of a folder under a publication. It creates no
// Chat or Task admission.
type Service struct{ d Dependencies }

// New returns the listing over d.
func New(d Dependencies) *Service {
	return &Service{d: d}
}
