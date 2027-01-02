package read

import (
	"context"

	readsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/read"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var approving = invocation.Call[wire.ChatReadonlyApprove, *chatv1.ReadApproved]{
	Response: "Empty",
}

// Approve records that the owner confirmed the account the page showed twice.
func (s *Server) Approve(ctx context.Context, in *chatv1.ReadApprove) (*chatv1.ReadApproved, error) {
	operation, err := named(ctx)
	if err != nil {
		return nil, err
	}
	seen := in.GetObservation()
	if err := s.reads.ApprovePreview(ctx, readsvc.ApprovePreviewCommand{
		OperationID:  operation,
		ID:           in.GetOperationId(),
		PrincipalKey: in.GetConfirmedPrincipalKey(),
		Seen: approval.AccountObservation{
			State:            seen.GetState(),
			Source:           seen.GetSource(),
			PrincipalKey:     seen.GetPrincipalKey(),
			ObservedAtMillis: seen.GetObservedAtMillis(),
			ExpiresAtMillis:  seen.GetExpiresAtMillis(),
		},
	}); err != nil {
		return nil, err
	}
	return &chatv1.ReadApproved{}, nil
}
