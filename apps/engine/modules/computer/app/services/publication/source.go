package publication

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// Source is the Settings authority of one root's current publication, as the
// root holds its parts when a call reads it.
type Source struct {
	Root *Service
	// Approvals reports that the held Store has the protected owner read.
	Approvals bool
	Native    store.Workspace
}

// Approval takes the Settings lease of the requested publication. It needs a
// native workspace and a Store with the owner approval read: without them it
// refuses before it judges the publication.
func (s Source) Approval(ctx context.Context, requested connector.Publication) (capability.CurrentOwnerApproval, error) {
	if !s.Approvals || s.Native == nil {
		return nil, s.Root.unavailable()
	}
	out, err := s.Root.Lease(ctx, LeaseQuery{Publication: requested})
	if err != nil {
		return nil, err
	}
	return out.Lease, nil
}
