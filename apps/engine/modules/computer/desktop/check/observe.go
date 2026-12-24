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

type observeBody struct {
	OperationID string `json:"operationId"`
}

type observeView struct {
	OperationID      string  `json:"operationId"`
	Phase            string  `json:"phase"`
	Mode             *string `json:"mode,omitempty"`
	CheckID          *string `json:"checkId,omitempty"`
	ReceiptDigest    *string `json:"receiptDigest,omitempty"`
	Delivery         string  `json:"delivery"`
	ReceiptAvailable bool    `json:"receiptAvailable"`
}

// observe is the read-only view of one original attempt. It carries no
// operation identity; polling it never publishes a phase, arms an expectation
// or obtains another dispatch right.
func (a *Adapter) observe() envelope.Method {
	return envelope.Method{Handle: func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
		if r.OperationID != "" || ipc.ValidateJSON(r.Body) != nil ||
			wire.Validate("ComputerCheckObserveRequest", r.Body) != nil {
			return envelope.InvalidRequest()
		}
		var req observeBody
		if json.Unmarshal(r.Body, &req) != nil || req.OperationID == "" {
			return envelope.InvalidRequest()
		}
		if !a.ready() {
			return nil, workspacect.StoreUnavailable()
		}
		e, err := a.owner.Observe(ctx, req.OperationID)
		if err != nil {
			return outcome(nil, err)
		}
		available := a.owner.ReceiptAvailable(ctx, req.OperationID)
		return outcome(observeResult(e, available), nil)
	}}
}

func observeResult(e domain.Entry, available bool) observeView {
	var mode, checkID, receipt *string
	if e.Scope != nil {
		m := string(e.Scope.Mode)
		mode = &m
		if e.Scope.CheckID != "" {
			id := e.Scope.CheckID
			checkID = &id
		}
	}
	if e.Receipt != nil {
		r := e.Receipt.Digest
		receipt = &r
	}
	return observeView{
		OperationID: e.Request.OperationID, Phase: string(e.Phase),
		Mode: mode, CheckID: checkID, ReceiptDigest: receipt, Delivery: "not_recorded", ReceiptAvailable: available,
	}
}
