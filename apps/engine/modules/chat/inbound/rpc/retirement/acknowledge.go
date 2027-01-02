package retirement

import (
	"context"
	"encoding/hex"

	retirementsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/retirement"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var acknowledging = invocation.Call[wire.CoreRetirementACK, *chatv1.RetirementAcknowledged]{
	Response: "CoreRetirementAcknowledged",
	Ended:    ended[wire.CoreRetirementACK],
}

// Acknowledge acknowledges the publication the request names.
func (s *Server) Acknowledge(ctx context.Context, in *chatv1.RetirementAcknowledge) (*chatv1.RetirementAcknowledged, error) {
	out, err := s.owner.AcknowledgeRetirement(ctx, retirementsvc.AcknowledgeRetirementCommand{
		HandoffID:     in.GetHandoffId(),
		ReceiptDigest: in.GetReceiptDigest(),
	})
	if err != nil {
		return nil, err
	}
	return &chatv1.RetirementAcknowledged{
		HandoffId:     in.GetHandoffId(),
		ReceiptDigest: in.GetReceiptDigest(),
		AckDigest:     hex.EncodeToString(out.Digest[:]),
	}, nil
}
