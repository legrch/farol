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
	unsent := false
	wrong := waitingScope()
	wrong.ChallengeSha256 = waitingReceipt
	_, answer = r.call("computer.custody.clear", "clear-1", wire.ComputerCustodyClear{Scope: wrong, Page: wire.ComputerCheckPage{State: "failed_before_submit", Dispatched: &unsent}, Claim: "done", Attempt: &attempt})
	if answer.Status != "refused" || !marked(file) {
		t.Fatal("a clear of another challenge", answer.Status, said(answer.Code))
	}
	_, answer = r.call("computer.custody.clear", "clear-2", wire.ComputerCustodyClear{Scope: waitingScope(), Page: wire.ComputerCheckPage{State: "failed_before_submit"}, Claim: "none"})
	if answer.Status != "refused" || !marked(file) {
		t.Fatal("a separate check leaves the earlier mark", answer.Status, said(answer.Code))
	}
	_, answer = r.call("computer.custody.clear", "clear-3", wire.ComputerCustodyClear{Scope: waitingScope(), Page: wire.ComputerCheckPage{State: "failed_before_submit", Dispatched: &unsent}, Claim: "done", Attempt: &attempt})
	if answer.Status != "refused" || file.saved.Flag("connectors.secureMcp.appVerificationPending") ||
		file.saved.Flag("setup.connect.outcomeUnknown") || len(r.claimed) != 1 {
		t.Fatal("clear", answer.Status, said(answer.Code))
	}
}

func TestMissingDispatchCannotWithdrawGrantedClaim(t *testing.T) {
	attempt := "lost"
	records, file := waiting(t, false)
	r := over(t, records, noProof{})
	_, grant := r.call("computer.custody.claim", "claim", wire.ComputerCustodyClaim{Scope: waitingScope(), Attempt: &attempt})
	if grant.Status != "done" || !marked(file) {
		t.Fatal(grant.Status)
	}
	_, answer := r.call("computer.custody.clear", "clear", wire.ComputerCustodyClear{Scope: waitingScope(), Page: wire.ComputerCheckPage{State: "failed_before_submit"}, Claim: "done", Attempt: &attempt})
	if answer.Status != "done" || answer.Withdrawn == nil || *answer.Withdrawn || !marked(file) {
		t.Fatal(answer.Status, answer.Withdrawn, marked(file))
	}
	// A replacement has the document but none of the first owner's rights.
	next := over(t, records, noProof{})
	next.tunnel.Running = true
	_, begin := next.call("computer.custody.begin", "", wire.ComputerCustodyBegin{})
	if said(begin.Code) != "CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN" || begin.Begun != nil {
		t.Fatal("restart", begin.Status, said(begin.Code))
	}
}
