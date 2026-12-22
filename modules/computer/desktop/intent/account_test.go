package intent

import (
	"context"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
	intentsvc "github.com/legrch/farol/modules/computer/app/services/intent"
)

func TestApprovalMapsTheConfirmationAndItsReceipt(t *testing.T) {
	f := newFixture()
	in := approval()
	got, err := f.adapter.Approve(context.Background(), "approve", in)
	if err != nil || *got != (wire.ChatReadIntentAccountApproved{Admission: response, ApprovalId: "approval", PrincipalKey: in.ConfirmedPrincipalKey}) {
		t.Fatal(got, err)
	}
	c := f.owner.approve
	want := intentsvc.Approval{ConfirmedPrincipalKey: in.ConfirmedPrincipalKey, State: "observed", Source: "provider-session-v1", PrincipalKey: observation.PrincipalKey, ObservedAtMillis: "1", ExpiresAtMillis: "100"}
	if c.OperationID != "approve" || c.Invalid || c.Receipt != held || c.Approval != want {
		t.Fatalf("%+v", c)
	}
	_, _ = f.adapter.Approve(context.Background(), "a b", in)
	if !f.owner.approve.Invalid {
		t.Fatal("invalid operation ID accepted")
	}
}

func TestRevocationMapsTheApprovalID(t *testing.T) {
	f := newFixture()
	in := wire.ChatReadIntentAccountRevoke{Admission: response, ApprovalId: "approval"}
	got, err := f.adapter.Revoke(context.Background(), "revoke", in)
	if err != nil || got.Admission != response {
		t.Fatal(got, err)
	}
	if c := f.owner.revoke; c.OperationID != "revoke" || c.Invalid || c.Receipt != held || c.ApprovalID != "approval" {
		t.Fatalf("%+v", c)
	}
	in.ApprovalId = ""
	_, _ = f.adapter.Revoke(context.Background(), "revoke", in)
	if !f.owner.revoke.Invalid {
		t.Fatal("invalid request accepted")
	}
}
