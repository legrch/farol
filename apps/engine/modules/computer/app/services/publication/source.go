package publication

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
)

// Source is the Settings authority of one root's current publication, as the
// root holds its parts when a call reads it.
type Source struct {
	Root   *Service
	Native store.Workspace
}

// Approval takes the Settings lease of the requested publication. It needs a
// native workspace: without one it refuses before it judges the publication.
func (s Source) Approval(ctx context.Context, requested wire.Publication) (capability.CurrentOwnerApproval, error) {
	if s.Native == nil {
		return nil, s.Root.unavailable()
	}
	out, err := s.Root.Lease(ctx, LeaseQuery{Publication: requested})
	if err != nil {
		return nil, err
	}
	return out.Lease, nil
}

// CurrentAuthority asks for the native workspace at lease time, including after
// a withdrawal. The source checks it before requesting any approval.
func CurrentAuthority(root *Service, native func() store.Files) func(context.Context, wire.Publication) (capability.CurrentOwnerApproval, error) {
	return func(ctx context.Context, requested wire.Publication) (capability.CurrentOwnerApproval, error) {
		return (Source{Root: root, Native: native()}).Approval(ctx, requested)
	}
}
