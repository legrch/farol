package connector

import (
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestASlotStatesAtMostOneProof(t *testing.T) {
	digest := "receipt-digest"
	binding := wire.ComputerConnectorBinding{BuildId: "build", ConnectorGeneration: "3"}
	folder := &wire.ComputerConnectorVerificationReceipt{Binding: binding, ChallengeSha256: "folder", WorkspaceId: "workspace"}
	catalogue := &wire.ComputerConnectorCatalogueVerificationReceipt{Binding: binding, ChallengeSha256: "catalogue"}

	got := proven(&wire.ComputerConnectorVerificationState{Receipt: folder, ReceiptSha256: &digest})
	if got == nil || got.ChallengeSHA256 != "folder" || got.WorkspaceID == nil || *got.WorkspaceID != "workspace" ||
		got.BuildID != "build" || got.ConnectorGeneration != "3" || got.ReceiptSHA256 != digest {
		t.Fatal(got)
	}
	got = proven(&wire.ComputerConnectorVerificationState{CatalogueReceipt: catalogue})
	if got == nil || got.ChallengeSHA256 != "catalogue" || got.WorkspaceID != nil || got.BuildID != "build" || got.ReceiptSHA256 != "" {
		t.Fatal(got)
	}
	for _, state := range []*wire.ComputerConnectorVerificationState{{}, {Receipt: folder, CatalogueReceipt: catalogue}} {
		if got := proven(state); got != nil {
			t.Fatal(got)
		}
	}
}
