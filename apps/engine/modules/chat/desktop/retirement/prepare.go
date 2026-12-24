package retirement

import (
	"context"
	"encoding/hex"

	app "github.com/legrch/farol/apps/engine/modules/chat/app/services/handoff"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

func prepare(owner Retirement) envelope.Method {
	return envelope.Method{Concurrent: true, Handle: func(ctx context.Context, request envelope.Request) (*envelope.Outcome, error) {
		var in wire.CoreRetirementPrepare
		if request.OperationID == "" || envelope.DecodeBody(request, "CoreRetirementPrepare", &in) != nil {
			return envelope.InvalidRequest()
		}
		out, err := owner.Prepare(ctx, app.PrepareCommand{HandoffID: in.HandoffId})
		if err != nil {
			return outcome("", nil, err)
		}
		return outcome("CoreRetirementPrepared", wire.CoreRetirementPrepared{HandoffId: out.Publication.HandoffID, ReceiptDigest: hex.EncodeToString(out.Publication.ReceiptDigest[:])}, nil)
	}}
}
