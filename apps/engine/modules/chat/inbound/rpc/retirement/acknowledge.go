package retirement

import (
	"context"
	"encoding/hex"

	retirementsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/retirement"
	"github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var acknowledging = invocation.Call[wire.CoreRetirementACK, *chat.RetirementAcknowledged]{
	Response: "CoreRetirementAcknowledged",
	Ended:    ended[wire.CoreRetirementACK],
}

// Acknowledge acknowledges the publication the request names.
func (s *Server) Acknowledge(ctx context.Context, in *chat.RetirementAcknowledge) (*chat.RetirementAcknowledged, error) {
	out, err := s.owner.AcknowledgeRetirement(ctx, retirementsvc.AcknowledgeRetirementCommand{
		HandoffID:     in.GetHandoffId(),
		ReceiptDigest: in.GetReceiptDigest(),
	})
	if err != nil {
		return nil, err
	}
	return &chat.RetirementAcknowledged{
		HandoffId:     in.GetHandoffId(),
		ReceiptDigest: in.GetReceiptDigest(),
		AckDigest:     hex.EncodeToString(out.Digest[:]),
	}, nil
}
