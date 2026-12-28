package custody

import (
	"reflect"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestAConfirmedCheckAnswersItsEvidence(t *testing.T) {
	records, file := waiting(t, false)
	folder := waitingFolder
	r := over(t, records, oneProof{ChallengeSHA256: waitingChallenge, WorkspaceID: &folder, BuildID: waitingBuild,
		ConnectorGeneration: "3", ReceiptSHA256: waitingReceipt})
	body := wire.ComputerCustodyConfirm{Scope: waitingScope()}
	// Without a client nothing is recorded, and a check that was sent is never
	// answered as refused.
	_, answer := r.call("computer.custody.confirm", "confirm-0", body)
	if answer.Status != "unknown" || said(answer.Code) != "CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN" || answer.Evidence != nil {
		t.Fatal("confirmed without a client", answer.Status, said(answer.Code))
	}
	r.tunnel.Running = true
	_, answer = r.call("computer.custody.confirm", "confirm-1", body)
	want := &wire.ComputerCustodyEvidence{RuntimeGeneration: waitingRuntime, ComputerGeneration: "2",
		WorkspaceId: &folder, ChallengeSha256: waitingChallenge, ReceiptSha256: waitingReceipt}
	if answer.Status != "done" || !reflect.DeepEqual(answer.Evidence, want) {
		t.Fatal("confirm", answer.Status, said(answer.Code), answer.Evidence)
	}
	if file.saved.Text("connectors.secureMcp.attachment.receiptSha256") != waitingReceipt || len(r.claimed) != 0 {
		t.Fatal("the attachment", r.claimed)
	}
}

func TestAConfirmationNamesItsCheck(t *testing.T) {
	r := route(t)
	outcome, _ := r.call("computer.custody.confirm", "confirm", []byte(`{}`))
	if outcome.Status != "refused" || outcome.Code != "invalid_ingress_request" || !untouched(r) {
		t.Fatal(outcome.Status, outcome.Code)
	}
}
