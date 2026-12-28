package check

import (
	"context"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var advancing = invocation.Call[wire.ComputerCheckAdvanceRequest, *computerv1.CheckAdvanceResponse]{
	Request: "ComputerCheckAdvanceRequest", Response: "ComputerCheckAdvanceResponse", Ended: ended[wire.ComputerCheckAdvanceRequest],
}

// dispatch is the one stage that can authorize a Send.
const dispatch = "dispatch"

// stages are the owner steps by the stage that asks for them. Only confirm
// records an attachment and answers what became of it.
var stages = map[string]func(context.Context, Owner, string) (domain.Entry, domain.AttachmentRecord, error){
	dispatch: func(ctx context.Context, owner Owner, id string) (domain.Entry, domain.AttachmentRecord, error) {
		return unrecorded(owner.Arm(ctx, id))
	},
	"sent": func(ctx context.Context, owner Owner, id string) (domain.Entry, domain.AttachmentRecord, error) {
		return unrecorded(owner.RetainSend(ctx, id, true))
	},
	"unknown": func(ctx context.Context, owner Owner, id string) (domain.Entry, domain.AttachmentRecord, error) {
		return unrecorded(owner.RetainSend(ctx, id, false))
	},
	"confirm": func(ctx context.Context, owner Owner, id string) (domain.Entry, domain.AttachmentRecord, error) {
		return owner.Confirm(ctx, id)
	},
	"refuse": func(ctx context.Context, owner Owner, id string) (domain.Entry, domain.AttachmentRecord, error) {
		return unrecorded(owner.RefuseBeforeDispatch(ctx, id))
	},
}

// unrecorded is the answer of a stage that records no attachment.
func unrecorded(entry domain.Entry, err error) (domain.Entry, domain.AttachmentRecord, error) {
	return entry, "", err
}

// Advance records exactly one owner step of a prepared attempt. Only the
// dispatch stage authorizes a Send, and only when the owner armed it; this
// adapter never Sends. The body names the attempt, never this call's own
// identity.
func (s *Server) Advance(ctx context.Context, in *computerv1.CheckAdvanceRequest) (*computerv1.CheckAdvanceResponse, error) {
	step, known := stages[in.GetStage()]
	if !known || in.GetOperationId() == "" || in.GetOperationId() == invocation.Operation(ctx) {
		return nil, errRequest
	}
	if !s.ready() {
		return nil, workspacect.StoreUnavailable()
	}
	entry, record, err := step(ctx, s.owner, in.GetOperationId())
	if err != nil {
		return nil, err
	}
	out := &computerv1.CheckAdvanceResponse{OperationId: entry.Request.OperationID, Phase: string(entry.Phase),
		SendAuthorized: in.GetStage() == dispatch, Attachment: optional(string(record))}
	if entry.Receipt != nil {
		out.ReceiptDigest = &entry.Receipt.Digest
	}
	return out, nil
}
