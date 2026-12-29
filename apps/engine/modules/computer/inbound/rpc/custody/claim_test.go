package custody

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestTheChecksOfAChallengeAnswerOverTheWire(t *testing.T) {
	r := route(t)
	challenge := sha256.Sum256([]byte("challenge"))
	digest := hex.EncodeToString(challenge[:])
	_, answer := r.call("computer.custody.begin", "", wire.ComputerCustodyBegin{})
	if answer.Status != "refused" || said(answer.Code) != "CONNECTOR_APP_TARGET_REQUIRED" || answer.Begun != nil {
		t.Fatal("begin", answer.Status, said(answer.Code))
	}
	r.claimed[digest] = []byte("{}")
	scope := wire.ComputerCustodyScope{TunnelId: "tunnel_fixture0000000000000000000000000", ConnectorGeneration: "1",
		ComputerGeneration: "1", RuntimeGeneration: "runtime", ChallengeSha256: digest, BuildId: strings.Repeat("a", 64)}
	// Nothing is verified or running over these fresh settings: each command is
	// refused by the key's owner and claims nothing.
	_, answer = r.call("computer.custody.claim", "operation-1", wire.ComputerCustodyClaim{Scope: scope})
	if answer.Status != "refused" || len(r.claimed) != 1 {
		t.Fatal("claim", answer.Status, said(answer.Code))
	}
	_, answer = r.call("computer.custody.clear", "operation-2", wire.ComputerCustodyClear{Scope: scope, Page: wire.ComputerCheckPage{State: "failed_before_submit"}, Claim: "none"})
	if answer.Status == "unknown" || answer.Status == "" {
		t.Fatal("clear", answer.Status, said(answer.Code))
	}
	_, answer = r.call("computer.custody.attach", "operation-3", wire.ComputerCustodyAttach{Scope: &scope})
	if answer.Status != "refused" || answer.Evidence != nil {
		t.Fatal("attach", answer.Status, said(answer.Code))
	}
}

func TestEveryMemberOfASeparateClaimReachesItsRecord(t *testing.T) {
	records, _ := waiting(t, true)
	r := over(t, records, noProof{})
	folder := waitingFolder
	separate := &wire.ComputerCustodySeparate{
		Expected: wire.ComputerCustodySeparateScope{TunnelId: waitingTunnel, AppName: waitingApp, ConnectorGeneration: "3",
			ComputerGeneration: "2", RuntimeGeneration: waitingRuntime, ChallengeSha256: waitingChallenge,
			BuildId: waitingBuild, WorkspaceId: &folder},
		Binding: wire.ComputerConnectorBinding{BuildId: waitingBuild, ProfileId: "profile-of-the-claim",
			BackendGeneration: "backend-of-the-claim", RuntimeId: "runtime-of-the-claim", ConnectorGeneration: "3"},
	}
	_, answer := r.call("computer.custody.claim", "claim-1", wire.ComputerCustodyClaim{Scope: waitingScope(), Separate: separate})
	if answer.Status != "done" || len(r.claimed) != 1 {
		t.Fatal("claim", answer.Status, said(answer.Code))
	}
	var record struct {
		Schema          int    `json:"schema"`
		ChallengeSha256 string `json:"challengeSha256"`
		Expected        map[string]any
		Binding         map[string]any
	}
	if err := json.Unmarshal(r.claimed[waitingChallenge], &record); err != nil {
		t.Fatal(err)
	}
	expected := map[string]any{"ownerAuthorized": true, "tunnelId": waitingTunnel, "appName": waitingApp,
		"connectorGeneration": float64(3), "computerGeneration": float64(2), "runtimeGeneration": waitingRuntime,
		"challengeSha256": waitingChallenge, "buildId": waitingBuild, "workspaceId": waitingFolder}
	binding := map[string]any{"buildId": waitingBuild, "profileId": "profile-of-the-claim",
		"backendGeneration": "backend-of-the-claim", "runtimeId": "runtime-of-the-claim", "connectorGeneration": "3"}
	if record.Schema != 2 || record.ChallengeSha256 != waitingChallenge ||
		!reflect.DeepEqual(record.Expected, expected) || !reflect.DeepEqual(record.Binding, binding) {
		t.Fatalf("the record: %s", r.claimed[waitingChallenge])
	}
}
