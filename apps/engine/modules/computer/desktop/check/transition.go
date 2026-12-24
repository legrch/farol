package check

import (
	"context"
	"encoding/json"

	workspacect "github.com/legrch/farol/apps/engine/modules/computer/contracts/workspace"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/ipc"
)

type transitionBody struct {
	OperationID string `json:"operationId"`
	Stage       string `json:"stage"`
}

type transitionView struct {
	OperationID    string  `json:"operationId"`
	Phase          string  `json:"phase"`
	SendAuthorized bool    `json:"sendAuthorized"`
	ReceiptDigest  *string `json:"receiptDigest,omitempty"`
}

// transition records exactly one owner step of a prepared attempt. Only the
// dispatch stage authorizes a Send, and only when the owner armed it; this
// adapter never Sends. The body names the attempt, never this request's own
// identity.
func (a *Adapter) transition() envelope.Method {
	return envelope.Method{Handle: func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
		if r.OperationID == "" || ipc.ValidateJSON(r.Body) != nil ||
			wire.Validate("ComputerCheckAdvanceRequest", r.Body) != nil {
			return envelope.InvalidRequest()
		}
		var req transitionBody
		if json.Unmarshal(r.Body, &req) != nil || req.OperationID == "" || req.OperationID == r.OperationID {
			return envelope.InvalidRequest()
		}
		if !a.ready() {
			return nil, workspacect.StoreUnavailable()
		}
		var e domain.Entry
		var err error
		var authorized bool
		switch req.Stage {
		case "dispatch":
			e, err = a.owner.Arm(ctx, req.OperationID)
			authorized = err == nil
		case "sent":
			e, err = a.owner.RetainSend(ctx, req.OperationID, true)
		case "unknown":
			e, err = a.owner.RetainSend(ctx, req.OperationID, false)
		case "confirm":
			e, err = a.owner.Confirm(ctx, req.OperationID)
		case "refuse":
			e, err = a.owner.RefuseBeforeDispatch(ctx, req.OperationID)
		default:
			return envelope.InvalidRequest()
		}
		if err != nil {
			return outcome(nil, err)
		}
		return outcome(transitionResult(e, authorized), nil)
	}}
}

func transitionResult(e domain.Entry, send bool) transitionView {
	var receipt *string
	if e.Receipt != nil {
		id := e.Receipt.Digest
		receipt = &id
	}
	return transitionView{e.Request.OperationID, string(e.Phase), send, receipt}
}
