package custody

import (
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestAClaimIsGrantedOnceAndOnlyItsOwnScopeWithdrawsTheMark(t *testing.T) {
	attempt := "first-check"
	records, file := waiting(t, false)
	r := over(t, records, noProof{})
	_, answer := r.call("computer.custody.claim", "claim-1", wire.ComputerCustodyClaim{Scope: waitingScope(), Attempt: &attempt})
	if answer.Status != "done" || len(r.claimed) != 1 || !marked(file) {
		t.Fatal("claim", answer.Status, said(answer.Code), len(r.claimed))
	}
	first := string(r.claimed[waitingChallenge])
	_, answer = r.call("computer.custody.claim", "claim-2", wire.ComputerCustodyClaim{Scope: waitingScope()})
	if answer.Status != "refused" || len(r.claimed) != 1 || string(r.claimed[waitingChallenge]) != first || !marked(file) {
		t.Fatal("a second claim", answer.Status, said(answer.Code))
	}
	wrong := waitingScope()
	wrong.ChallengeSha256 = waitingReceipt
	_, answer = r.call("computer.custody.clear", "clear-1", wire.ComputerCustodyClear{Scope: wrong, Page: wire.ComputerCheckPage{State: "failed_before_submit"}, Claim: "done", Attempt: &attempt})
	if answer.Status != "refused" || !marked(file) {
		t.Fatal("a clear of another challenge", answer.Status, said(answer.Code))
	}
	_, answer = r.call("computer.custody.clear", "clear-2", wire.ComputerCustodyClear{Scope: waitingScope(), Page: wire.ComputerCheckPage{State: "failed_before_submit"}, Claim: "none"})
	if answer.Status != "refused" || !marked(file) {
		t.Fatal("a separate check leaves the earlier mark", answer.Status, said(answer.Code))
	}
	_, answer = r.call("computer.custody.clear", "clear-3", wire.ComputerCustodyClear{Scope: waitingScope(), Page: wire.ComputerCheckPage{State: "failed_before_submit"}, Claim: "done", Attempt: &attempt})
	if answer.Status != "refused" || file.saved.Flag("connectors.secureMcp.appVerificationPending") ||
		file.saved.Flag("setup.connect.outcomeUnknown") || len(r.claimed) != 1 {
		t.Fatal("clear", answer.Status, said(answer.Code))
	}
}
