package access

import (
	"context"

	"github.com/legrch/farol/modules/computer/app/port"
)

// Inspector adapts WithClosedInspection to the Computer application port. It is
// stateless: the lock, synchronous visitor, final recheck and every error stay
// exactly those of WithClosedInspection.
type Inspector struct{}

var _ port.ClosedAccessInspector = Inspector{}

func (Inspector) InspectAccess(ctx context.Context, root string, binding port.ClosedAccessBinding, expected [32]byte, visit func(port.ClosedAccessInspection) error) error {
	var visitor func(ClosedInspection) error
	if visit != nil {
		visitor = func(v ClosedInspection) error {
			return visit(port.ClosedAccessInspection{
				Binding: port.ClosedAccessBinding{ProfileID: v.Binding.ProfileID, OwnerID: v.Binding.OwnerID, ComputerID: v.Binding.ComputerID},
				Digest:  v.Digest,
				Status:  port.ClosedAccessStatus{Revision: v.Status.Revision, Generation: v.Status.Generation, ApprovalPresent: v.Status.ApprovalPresent},
			})
		}
	}
	return WithClosedInspection(ctx, root, Binding{ProfileID: binding.ProfileID, OwnerID: binding.OwnerID, ComputerID: binding.ComputerID}, expected, visitor)
}
