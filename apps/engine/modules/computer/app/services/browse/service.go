// Package browse owns the owner Settings listing of an approved folder under the
// publication the desktop holds.
package browse

import (
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// Deps are the parts of one root as it holds them when a call reads
// them.
type Deps struct {
	// Folders reads the folder under the lease.
	Folders capabilityport.DirectoryBrowser
	// Renew refreshes the current approval. It alone knows whether the root is
	// unknown.
	Renew capabilityport.Refresher
	// Lease takes the approval of exactly one publication.
	Lease capabilityport.Leases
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
