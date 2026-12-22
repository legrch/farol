package retirement

import (
	"context"
	"encoding/hex"

	wire "github.com/legrch/farol/gen/desktop/v1"
	app "github.com/legrch/farol/modules/chat/app/services/handoff"
	"github.com/legrch/farol/transport/desktop"
)

func prepare(owner Retirement) desktop.Method {
	return desktop.Method{Concurrent: true, Handle: func(ctx context.Context, request desktop.Request) (*desktop.Outcome, error) {
		var in wire.CoreRetirementPrepare
		if request.OperationID == "" || desktop.DecodeBody(request, "CoreRetirementPrepare", &in) != nil {
			return desktop.InvalidRequest()
		}
		out, err := owner.Prepare(ctx, app.PrepareCommand{HandoffID: in.HandoffId})
		if err != nil {
			return outcome("", nil, err)
		}
		return outcome("CoreRetirementPrepared", wire.CoreRetirementPrepared{HandoffId: out.Publication.HandoffID, ReceiptDigest: hex.EncodeToString(out.Publication.ReceiptDigest[:])}, nil)
	}}
}
