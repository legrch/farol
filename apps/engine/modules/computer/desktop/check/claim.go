package check

import (
	"context"
	"encoding/json"

	workspacect "github.com/legrch/farol/apps/engine/modules/computer/contracts/workspace"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/transport/desktop"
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
func (a *Adapter) claim() desktop.Method {
	return desktop.Method{Handle: func(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
		if r.OperationID == "" || ipc.ValidateJSON(r.Body) != nil ||
			wire.Validate("ComputerCheckClaimRequest", r.Body) != nil {
			return desktop.InvalidRequest()
		}
		var req claimBody
		if json.Unmarshal(r.Body, &req) != nil || req.OperationID != r.OperationID {
			return desktop.InvalidRequest()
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
