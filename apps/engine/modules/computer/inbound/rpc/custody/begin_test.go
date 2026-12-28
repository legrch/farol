package custody

import (
	"reflect"
	"strconv"
	"strings"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestABeginNamesTheScopeAndTheTextThatAClaimIsAskedOver(t *testing.T) {
	records, file := waiting(t, false)
	r := over(t, records, noProof{})
	ask := func(body wire.ComputerCustodyBegin) wire.ComputerCustodyAnswer {
		t.Helper()
		_, answer := r.call("computer.custody.begin", "", body)
		return answer
	}
	if answer := ask(wire.ComputerCustodyBegin{}); said(answer.Code) != "CONNECTOR_APP_VERIFICATION_NOT_READY" || answer.Begun != nil {
		t.Fatal("a stopped connector", answer.Status, said(answer.Code))
	}
	r.tunnel.Running = true
	answer := ask(wire.ComputerCustodyBegin{})
	if answer.Status != "done" || answer.Begun == nil || !reflect.DeepEqual(answer.Begun.Scope, waitingScope()) ||
		!strings.Contains(answer.Begun.Prompt, strconv.Quote(waitingApp)) || !strings.Contains(answer.Begun.Prompt, waitingFolder) {
		t.Fatal(answer.Status, said(answer.Code), answer.Begun)
	}
	scope := answer.Begun.Scope
	if answer = ask(wire.ComputerCustodyBegin{Scope: &scope}); answer.Status != "done" {
		t.Fatal("the same scope", said(answer.Code))
	}
	other := scope
	other.ChallengeSha256 = waitingReceipt
	if answer = ask(wire.ComputerCustodyBegin{Scope: &other}); said(answer.Code) != "CONNECTOR_APP_VERIFICATION_STATE_CHANGED" {
		t.Fatal("another scope", answer.Status, said(answer.Code))
	}
	if len(r.claimed) != 0 || marked(file) {
		t.Fatal("a question claimed the challenge or marked the check")
	}
	if _, answer = r.call("computer.custody.claim", "claim-1", wire.ComputerCustodyClaim{Scope: scope}); answer.Status != "done" {
		t.Fatal("the claim over it", said(answer.Code))
	}
	separate := wire.ComputerCustodySeparateScope{TunnelId: scope.TunnelId, AppName: waitingApp, ConnectorGeneration: scope.ConnectorGeneration,
		ComputerGeneration: scope.ComputerGeneration, RuntimeGeneration: scope.RuntimeGeneration, ChallengeSha256: scope.ChallengeSha256,
		BuildId: scope.BuildId, WorkspaceId: scope.WorkspaceId}
	if answer = ask(wire.ComputerCustodyBegin{Separate: &separate}); said(answer.Code) != "CONNECTOR_APP_VERIFICATION_ALREADY_ATTEMPTED" {
		t.Fatal("a consumed challenge", answer.Status, said(answer.Code))
	}
	if answer = ask(wire.ComputerCustodyBegin{}); said(answer.Code) != "CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN" {
		t.Fatal("a second first check", answer.Status, said(answer.Code))
	}
	if outcome, _ := r.call("computer.custody.begin", "operation-1", wire.ComputerCustodyBegin{}); outcome.Status == "ok" {
		t.Fatal("a question under an operation ID")
	}
}
