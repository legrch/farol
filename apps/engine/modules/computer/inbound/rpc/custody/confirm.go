package custody

import (
	"context"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/custody"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
)

// Confirm waits for the proof of a claimed check and records it.
func (s *Server) Confirm(ctx context.Context, in *computerv1.CustodyConfirm) (*computerv1.CustodyAnswer, error) {
	result, err := s.custody.Confirm(ctx, service.ConfirmCommand{Scope: scope(in.GetScope())})
	if err != nil {
		return nil, err
	}
	return s.attached(ctx, service.AttachResult(*result))
}
