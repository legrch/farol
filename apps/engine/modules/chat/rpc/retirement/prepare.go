package retirement

import (
	"context"
	"encoding/hex"

	app "github.com/legrch/farol/apps/engine/modules/chat/app/services/handoff"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var preparing = invocation.Call[wire.CoreRetirementPrepare, *chatv1.RetirementPrepared]{
	Request: "CoreRetirementPrepare", Response: "CoreRetirementPrepared", Ended: ended[wire.CoreRetirementPrepare],
	Result: func(out *chatv1.RetirementPrepared) (any, error) {
		return wire.CoreRetirementPrepared{HandoffId: out.GetHandoffId(), ReceiptDigest: out.GetReceiptDigest()}, nil
	},
}

// Prepare retires this backend and answers with the publication of it.
func (s *Server) Prepare(ctx context.Context, in *chatv1.RetirementPrepare) (*chatv1.RetirementPrepared, error) {
	out, err := s.owner.Prepare(ctx, app.PrepareCommand{HandoffID: in.GetHandoffId()})
	if err != nil {
		return nil, err
	}
	return &chatv1.RetirementPrepared{HandoffId: out.Publication.HandoffID, ReceiptDigest: hex.EncodeToString(out.Publication.ReceiptDigest[:])}, nil
}
