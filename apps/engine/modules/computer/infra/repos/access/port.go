package access

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/inspection"
)

// Inspector adapts WithClosedInspection to the Computer application port. It is
// stateless: the lock, synchronous visitor, final recheck and every error stay
// exactly those of WithClosedInspection.
type Inspector struct{}

var _ repo.ClosedAccessInspector = Inspector{}

func (Inspector) InspectAccess(ctx context.Context, root string, binding inspection.AccessBinding, expected [32]byte, visit func(inspection.AccessInspection) error) error {
	return WithClosedInspection(ctx, root, repoBinding(binding), expected, accessVisitor(visit))
}

func repoBinding(b inspection.AccessBinding) Binding {
	return Binding{ProfileID: b.ProfileID, OwnerID: b.OwnerID, ComputerID: b.ComputerID}
}

// A nil visitor stays nil so WithClosedInspection keeps its own refusal for it.
func accessVisitor(visit func(inspection.AccessInspection) error) func(ClosedInspection) error {
	if visit == nil {
		return nil
	}
	return func(v ClosedInspection) error {
		return visit(inspection.AccessInspection{
			Binding: inspection.AccessBinding{ProfileID: v.Binding.ProfileID, OwnerID: v.Binding.OwnerID, ComputerID: v.Binding.ComputerID},
			Digest:  v.Digest,
			Status:  inspection.AccessStatus{Revision: v.Status.Revision, Generation: v.Status.Generation, ApprovalPresent: v.Status.ApprovalPresent},
		})
	}
}
