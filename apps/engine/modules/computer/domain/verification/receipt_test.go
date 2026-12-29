package verification

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
)

func TestReceiptScope(t *testing.T) {
	state := wire.VerificationState{Binding: wire.Binding{BuildID: "build", ProfileID: "profile", BackendGeneration: "backend", RuntimeID: "runtime", ConnectorGeneration: "1"}}
	execution := wire.Execution{OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: "1", ParticipantID: "participant", TurnID: "turn", Generation: "1"}
	proof := connector.ConnectorVerification{Catalogue: true, WorkspaceID: "work"}
	if Attach(&state, execution, proof) || state.CatalogueReceipt != nil {
		t.Fatal(state)
	}
	proof.Catalogue = false
	if !Attach(&state, execution, proof) || state.Receipt.WorkspaceID != "work" || state.ReceiptSHA256 != nil {
		t.Fatal(state)
	}
}
