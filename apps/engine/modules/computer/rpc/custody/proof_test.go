package custody

import (
	"reflect"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestARecordedAttachmentAnswersItsEvidence(t *testing.T) {
	records, file := waiting(t, false)
	folder := waitingFolder
	r := over(t, records, oneProof{ChallengeSHA256: waitingChallenge, WorkspaceID: &folder, BuildID: waitingBuild,
		ConnectorGeneration: "3", ReceiptSHA256: waitingReceipt})
	scope := waitingScope()
	wanted := &wire.ComputerCustodyWanted{WorkspaceId: &folder}
	// The request says that a client runs, and this process has none.
	_, answer := r.call("computer.custody.attach", "attach-0", wire.ComputerCustodyAttach{Scope: &scope, Wanted: wanted})
	if answer.Status != "refused" || answer.Evidence != nil {
		t.Fatal("attached without a client", answer.Status, said(answer.Code))
	}
	r.tunnel.Running = true
	_, answer = r.call("computer.custody.attach", "attach-1", wire.ComputerCustodyAttach{Scope: &scope, Wanted: wanted})
	want := &wire.ComputerCustodyEvidence{RuntimeGeneration: waitingRuntime, ComputerGeneration: "2",
		WorkspaceId: &folder, ChallengeSha256: waitingChallenge, ReceiptSha256: waitingReceipt}
	if answer.Status != "done" || !reflect.DeepEqual(answer.Evidence, want) {
		t.Fatal("attach", answer.Status, said(answer.Code), answer.Evidence)
	}
	if file.saved.Text("connectors.secureMcp.attachment.receiptSha256") != waitingReceipt {
		t.Fatal("no attachment was saved")
	}
	// What is attached proved a folder: it is no evidence where none is wanted,
	// and it is where the request does not say.
	_, answer = r.call("computer.custody.attach", "attach-2", wire.ComputerCustodyAttach{Wanted: &wire.ComputerCustodyWanted{}})
	if answer.Evidence != nil {
		t.Fatal("evidence of a folder nobody wanted", answer.Status, said(answer.Code), answer.Evidence)
	}
	_, answer = r.call("computer.custody.attach", "attach-3", wire.ComputerCustodyAttach{})
	if answer.Status != "done" || !reflect.DeepEqual(answer.Evidence, want) {
		t.Fatal("the attachment", answer.Status, said(answer.Code), answer.Evidence)
	}
}
