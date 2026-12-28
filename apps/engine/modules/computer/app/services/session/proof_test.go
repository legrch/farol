package session

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func TestASlotStatesAtMostOneProof(t *testing.T) {
	digest := "receipt-digest"
	binding := connector.Binding{BuildID: "build", ConnectorGeneration: "3"}
	folder := &connector.VerificationReceipt{Binding: binding, ChallengeSHA256: "folder", WorkspaceID: "workspace"}
	catalogue := &connector.CatalogueReceipt{Binding: binding, ChallengeSHA256: "catalogue"}

	got := proven(connector.VerificationState{Receipt: folder, ReceiptSHA256: &digest})
	if got == nil || got.ChallengeSHA256 != "folder" || got.WorkspaceID == nil || *got.WorkspaceID != "workspace" ||
		got.BuildID != "build" || got.ConnectorGeneration != "3" || got.ReceiptSHA256 != digest {
		t.Fatal(got)
	}
	got = proven(connector.VerificationState{CatalogueReceipt: catalogue})
	if got == nil || got.ChallengeSHA256 != "catalogue" || got.WorkspaceID != nil || got.BuildID != "build" || got.ReceiptSHA256 != "" {
		t.Fatal(got)
	}
	for _, state := range []connector.VerificationState{{}, {Receipt: folder, CatalogueReceipt: catalogue}} {
		if got := proven(state); got != nil {
			t.Fatal(got)
		}
	}
}

// A proof is read from whatever slot is current, as the host reads it, within
// one bound over both reads.
func TestAProofIsReadUnderTheCurrentBindingWithinTenSeconds(t *testing.T) {
	c := newCheckHarness(t, true)
	c.slot().expectedStatusCheckID, c.slot().statusSendRecorded = testCheck, true
	var bounds []time.Duration
	proofs := Proofs{Sessions: c.service, WithTimeout: func(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
		bounds = append(bounds, d)
		return context.WithCancel(ctx)
	}}
	got, err := proofs.Proof(context.Background())
	if err != nil || got == nil || got.WorkspaceID == nil || *got.WorkspaceID != "work" || got.ChallengeSHA256 != digestOf("challenge") || got.BuildID != c.binding.BuildID {
		t.Fatal(got, err)
	}
	if len(bounds) != 1 || bounds[0] != 10*time.Second || c.slot().statusCheckID != "" {
		t.Fatal("bounds", bounds, c.state())
	}
	c.service.current = nil
	if got, err := proofs.Proof(context.Background()); got != nil || !errors.Is(err, errUnavailable) {
		t.Fatal(got, err)
	}
}
