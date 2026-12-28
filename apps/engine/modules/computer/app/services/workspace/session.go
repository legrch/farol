package workspace

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

// Session is the workspace reads as the connector session asks them for the
// verification of the slot whose attachment is A.
type Session[A any] struct {
	// Route is the workspace and the clock the slot's route serves now.
	Route func(A) (store.Workspace, port.Clock)
	// Refusal is the boundary form of a refused inspection.
	Refusal func(error) error
}

// InspectVerification runs the one inspection over the verification's lease and
// the slot's route.
func (s Session[A]) InspectVerification(ctx context.Context, attachment A, lease capability.VerificationLease, in capability.VerificationInspection) (*folder.VerificationInspected, error) {
	native, clock := s.Route(attachment)
	service, err := NewForExecution(lease, native, clock)
	if err != nil {
		return nil, err
	}
	out, err := service.Verify(ctx, VerifyQuery{VerificationInspection: in})
	if err != nil {
		return nil, s.Refusal(err)
	}
	return &out.VerificationInspected, nil
}
