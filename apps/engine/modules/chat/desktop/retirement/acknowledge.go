package retirement

import (
	"context"
	"encoding/hex"

	app "github.com/legrch/farol/apps/engine/modules/chat/app/services/handoff"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

func acknowledge(owner Retirement) envelope.Method {
	return envelope.Method{Concurrent: true, Handle: func(ctx context.Context, request envelope.Request) (*envelope.Outcome, error) {
		var in wire.CoreRetirementACK
		if request.OperationID == "" || envelope.DecodeBody(request, "CoreRetirementACK", &in) != nil {
			return envelope.InvalidRequest()
		}
		out, err := owner.Acknowledge(ctx, app.RetirementAcknowledgeCommand{HandoffID: in.HandoffId, ReceiptDigest: in.ReceiptDigest})
		if err != nil {
			return outcome("", nil, err)
		}
		return outcome("CoreRetirementAcknowledged", wire.CoreRetirementAcknowledged{HandoffId: in.HandoffId, ReceiptDigest: in.ReceiptDigest, AckDigest: hex.EncodeToString(out.Digest[:])}, nil)
	}}
}
