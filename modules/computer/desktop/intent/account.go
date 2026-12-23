package intent

import (
	"context"

	wire "github.com/legrch/farol/gen/desktop/v1"
	intentsvc "github.com/legrch/farol/modules/computer/app/services/intent"
	"github.com/legrch/farol/transport/desktop"
)

// Approval and revocation leave the pipe reader as resolution does.
func (a *Adapter) approval() desktop.Method {
	return desktop.Method{Concurrent: true, Handle: func(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
		var in wire.ChatReadIntentAccountApprove
		if r.OperationID == "" || desktop.DecodeBody(r, "ChatReadIntentAccountApprove", &in) != nil {
			return desktop.InvalidRequest()
		}
		v, err := a.Approve(ctx, r.OperationID, in)
		return Outcome("ChatReadIntentAccountApproved", v, err)
	}}
}

// Approve records the owner's explicit account confirmation.
func (a *Adapter) Approve(ctx context.Context, operation string, in wire.ChatReadIntentAccountApprove) (*wire.ChatReadIntentAccountApproved, error) {
	if a.owner == nil {
		return nil, unavailable()
	}
	seen := in.Observation
	out, err := a.owner.Approve(ctx, intentsvc.ApproveCommand{
		OperationID: operation, Invalid: invalid(operation, "ChatReadIntentAccountApprove", in), Receipt: receipt(in.Admission),
		Approval: intentsvc.Approval{ConfirmedPrincipalKey: in.ConfirmedPrincipalKey, State: seen.State, Source: seen.Source, PrincipalKey: seen.PrincipalKey, ObservedAtMillis: seen.ObservedAtMillis, ExpiresAtMillis: seen.ExpiresAtMillis},
	})
	if err != nil {
		return nil, err
	}
	return &wire.ChatReadIntentAccountApproved{Admission: in.Admission, ApprovalId: out.Approved.ApprovalID, PrincipalKey: out.Approved.PrincipalKey}, nil
}

func (a *Adapter) revocation() desktop.Method {
	return desktop.Method{Concurrent: true, Handle: func(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
		var in wire.ChatReadIntentAccountRevoke
		if r.OperationID == "" || desktop.DecodeBody(r, "ChatReadIntentAccountRevoke", &in) != nil {
			return desktop.InvalidRequest()
		}
		v, err := a.Revoke(ctx, r.OperationID, in)
		return Outcome("ChatReadIntentWithdrawn", v, err)
	}}
}

// Revoke withdraws one preview's account approval.
func (a *Adapter) Revoke(ctx context.Context, operation string, in wire.ChatReadIntentAccountRevoke) (*wire.ChatReadIntentWithdrawn, error) {
	if a.owner == nil {
		return nil, unavailable()
	}
	if _, err := a.owner.Revoke(ctx, intentsvc.RevokeCommand{OperationID: operation, Invalid: invalid(operation, "ChatReadIntentAccountRevoke", in), Receipt: receipt(in.Admission), ApprovalID: in.ApprovalId}); err != nil {
		return nil, err
	}
	return &wire.ChatReadIntentWithdrawn{Admission: in.Admission}, nil
}
