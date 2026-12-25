package check

import (
	"context"
	"encoding/json"

	workspacect "github.com/legrch/farol/apps/engine/modules/computer/contracts/workspace"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/ipc"
)

type claimBody struct {
	OperationID string `json:"operationId"`
	Fingerprint string `json:"fingerprint"`
}

type claimView struct {
	OperationID string `json:"operationId"`
	Phase       string `json:"phase"`
	First       bool   `json:"first"`
}

// claim captures the original attempt before any scope is resolved. Only the
// first claim of an operation is fresh; the body identity is the request's.
func (a *Adapter) claim() envelope.Method {
	return envelope.Method{Handle: func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
		if r.OperationID == "" || ipc.ValidateJSON(r.Body) != nil ||
			wire.Validate("ComputerCheckClaimRequest", r.Body) != nil {
			return envelope.InvalidRequest()
		}
		var req claimBody
		if json.Unmarshal(r.Body, &req) != nil || req.OperationID != r.OperationID {
			return envelope.InvalidRequest()
		}
		if !a.ready() {
			return nil, workspacect.StoreUnavailable()
		}
		e, first, err := a.owner.Claim(ctx, req.OperationID, req.Fingerprint)
		if err != nil {
			return outcome(nil, err)
		}
		return outcome(claimView{e.Request.OperationID, string(e.Phase), first}, nil)
	}}
}
