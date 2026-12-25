package custody

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/fence"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/custody"
	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// An invented value in the shape of a key: no account accepts it.
const marker = "fixture-runtime-key-marker-0000000000"

type keyFile struct {
	saved []connector.Secret
	// stored runs as a key is saved.
	stored func()
}

func (k *keyFile) Stored() (bool, error) { return len(k.saved) > 0, nil }
func (k *keyFile) Digest() (string, bool, error) {
	if len(k.saved) == 0 {
		return "", false, nil
	}
	return k.saved[len(k.saved)-1].Digest(), true, nil
}
func (k *keyFile) Store(value connector.Secret) error {
	k.saved = append(k.saved, value)
	if k.stored != nil {
		k.stored()
	}
	return nil
}
func (k *keyFile) Sweep() error               { return nil }
func (k *keyFile) Reference() (string, error) { return "file:/private/control-plane-api-key", nil }

type claimFiles map[string][]byte

func (c claimFiles) Claimed(challenge string) (bool, error) {
	_, held := c[challenge]
	return held, nil
}
func (c claimFiles) Claim(challenge string, record []byte) error {
	if _, held := c[challenge]; held {
		return repo.ClaimConsumed
	}
	c[challenge] = record
	return nil
}

type noProof struct{}

func (noProof) Proof(context.Context) (*capability.VerificationProof, error) { return nil, nil }

type routed struct {
	t       *testing.T
	methods map[string]envelope.Method
	keys    *keyFile
	claimed claimFiles
	owned   *reservation
	tunnel  *client.TunnelState
}

// reservation is this process's owner of the authority, held by another where
// taken.
type reservation struct{ taken bool }

func (r *reservation) ReserveKeyChange(context.Context) (func(), capability.Recorded) {
	if r.taken {
		return nil, capability.Recorded{Status: capability.RecordRefused, Code: "AUTHORITY_CHANGE_IN_PROGRESS"}
	}
	r.taken = true
	return func() { r.taken = false }, capability.Recorded{}
}

func route(t *testing.T) routed {
	t.Helper()
	out, _ := records(t)
	return over(t, out, noProof{})
}

func over(t *testing.T, records Records, proofs capability.VerificationProofs) routed {
	t.Helper()
	keys, claimed, ids, owned := &keyFile{}, claimFiles{}, fence.New(), &reservation{}
	tunnel := new(client.TunnelState)
	calls := Calls{
		Custody: service.New(service.Dependencies{
			Authority: owned, Records: records, Keys: keys, Claims: claimed,
			Process: Process{Tunnel: func() client.TunnelState { return *tunnel }, Starts: starts{},
				Left: func(context.Context) error { return nil }},
			Proofs: proofs, BuildID: strings.Repeat("a", 64),
			Now: time.Now, NewID: func() string { return "00000000-0000-4000-8000-000000000002" },
		}),
		State: func(context.Context) (wire.SettingsDocumentState, error) {
			return wire.SettingsDocumentState{Sequence: "1", Served: "none"}, nil
		},
		Claim: ids.Claim,
	}
	return routed{t: t, methods: calls.Methods(), keys: keys, claimed: claimed, owned: owned, tunnel: tunnel}
}

func (r routed) call(method, operation string, body any) (*envelope.Outcome, wire.ComputerCustodyAnswer) {
	r.t.Helper()
	raw, ok := body.([]byte)
	if !ok {
		encoded, err := json.Marshal(body)
		if err != nil {
			r.t.Fatal(err)
		}
		raw = encoded
	}
	outcome, err := r.methods[method].Handle(context.Background(), envelope.Request{RequestID: "request", OperationID: operation, Body: raw})
	if err != nil || outcome == nil {
		r.t.Fatal(method, err)
	}
	if said, _ := json.Marshal(outcome); strings.Contains(string(said), marker) || strings.Contains(string(said), "control-plane-api-key") {
		r.t.Fatal(method, "an answer carries the key or names its file")
	}
	var answer wire.ComputerCustodyAnswer
	if outcome.Status == "ok" {
		if err := json.Unmarshal(outcome.Data, &answer); err != nil {
			r.t.Fatal(err)
		}
	}
	return outcome, answer
}

func change(key *string) wire.ComputerCustodyConfigure {
	return wire.ComputerCustodyConfigure{TunnelId: "tunnel_fixture0000000000000000000000000", Key: key}
}

func said(code *string) string {
	if code == nil {
		return ""
	}
	return *code
}

func TestAKeyIsSavedOnceUnderItsOperation(t *testing.T) {
	r := route(t)
	key := marker
	// Another change holds the authority, whatever the request says of it.
	r.owned.taken = true
	_, answer := r.call("computer.custody.configure", "operation-1", change(&key))
	if answer.Status != "refused" || said(answer.Code) != "AUTHORITY_CHANGE_IN_PROGRESS" || len(r.keys.saved) != 0 {
		t.Fatal("unreserved", answer.Status, said(answer.Code))
	}
	if outcome, _ := r.call("computer.custody.configure", "operation-1", change(&key)); outcome.Status != "refused" || outcome.Code != codeRepeated || len(r.keys.saved) != 0 {
		t.Fatal("repeated", outcome.Status, outcome.Code)
	}
	r.owned.taken = false
	_, answer = r.call("computer.custody.configure", "operation-2", change(&key))
	if r.owned.taken || answer.Status != "done" || answer.Code != nil || answer.State.Sequence != "1" {
		t.Fatal(answer.Status, said(answer.Code))
	}
	if len(r.keys.saved) != 1 || r.keys.saved[0].Reveal() != marker {
		t.Fatal("the key file holds another value")
	}
	_, answer = r.call("computer.custody.settle", "operation-3", struct{}{})
	if answer.Status != "done" || answer.Stored == nil || !*answer.Stored {
		t.Fatal("settle", answer.Status, said(answer.Code))
	}
}

func TestAnInvalidBodyIsRefusedWithoutItsText(t *testing.T) {
	r := route(t)
	for name, body := range map[string][]byte{
		"an unknown member": []byte(`{"tunnelId":"t","key":"` + marker + `","more":1}`),
		"no tunnel":         []byte(`{"key":"` + marker + `"}`),
		"a claimed fact":    []byte(`{"tunnelId":"t","key":"` + marker + `","reserved":true}`),
		"no JSON":           []byte(`{"key":"` + marker),
	} {
		outcome, _ := r.call("computer.custody.configure", "operation-"+name[:4], body)
		if outcome.Status == "ok" || len(r.keys.saved) != 0 {
			t.Fatal(name, outcome.Status)
		}
	}
	for _, method := range []string{"computer.custody.configure", "computer.custody.claim", "computer.custody.clear", "computer.custody.attach", "computer.custody.settle"} {
		if outcome, _ := r.call(method, "", struct{}{}); outcome.Status == "ok" {
			t.Fatal(method, "an effect without an operation ID")
		}
	}
}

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
	_, answer = r.call("computer.custody.clear", "operation-2", wire.ComputerCustodyClear{Scope: scope})
	if answer.Status == "unknown" || answer.Status == "" {
		t.Fatal("clear", answer.Status, said(answer.Code))
	}
	_, answer = r.call("computer.custody.attach", "operation-3", wire.ComputerCustodyAttach{Scope: &scope})
	if answer.Status != "refused" || answer.Evidence != nil {
		t.Fatal("attach", answer.Status, said(answer.Code))
	}
}

const (
	waitingTunnel = "tunnel_ui_fixture"
	waitingFolder = "00000000-0000-4000-8000-000000000001"
	waitingApp    = "Fixture app"
)

var (
	waitingBuild     = strings.Repeat("a", 64)
	waitingRuntime   = strings.Repeat("b", 64)
	waitingChallenge = strings.Repeat("c", 64)
	waitingReceipt   = strings.Repeat("d", 64)
)

// waiting is a saved document whose ready runtime waits for one challenge, with
// a connector generation and a Computer generation that no member can stand in
// for, served by the real settings owner.
func waiting(t *testing.T, pending bool) (Records, *memory) {
	t.Helper()
	held := challenged(t)
	for path, generation := range map[string]uint64{
		"connectors.secureMcp.generation":                     3,
		"connectors.secureMcp.runtime.connectorGeneration":    3,
		"connectors.secureMcp.chatgptApp.connectorGeneration": 3,
		"computer.generation":                                 2,
		"connectors.secureMcp.runtime.computerGeneration":     2,
		"connectors.secureMcp.challenge.computerGeneration":   2,
		"setup.computer.verified.configRevision":              2,
	} {
		held = held.With(path, generation)
	}
	if pending {
		held = held.With("connectors.secureMcp.appVerificationPending", true).With("setup.connect.outcomeUnknown", true)
	}
	file := &memory{saved: held}
	owner := app.New(app.Dependencies{Documents: file, History: file, NewID: func() string { return "00000000-0000-4000-8000-000000000001" }})
	if _, err := owner.Initialize(context.Background(), app.InitializeCommand{}); err != nil {
		t.Fatal(err)
	}
	return Records{Settings: owner}, file
}

func waitingScope() wire.ComputerCustodyScope {
	folder, label := waitingFolder, waitingApp
	return wire.ComputerCustodyScope{TunnelId: waitingTunnel, ConnectorGeneration: "3", ComputerGeneration: "2",
		RuntimeGeneration: waitingRuntime, ChallengeSha256: waitingChallenge, BuildId: waitingBuild,
		WorkspaceId: &folder, AppName: &label}
}

func marked(file *memory) bool {
	return file.saved.Flag("connectors.secureMcp.appVerificationPending") && file.saved.Flag("setup.connect.outcomeUnknown")
}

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

func TestAClaimIsGrantedOnceAndOnlyItsOwnScopeWithdrawsTheMark(t *testing.T) {
	records, file := waiting(t, false)
	r := over(t, records, noProof{})
	_, answer := r.call("computer.custody.claim", "claim-1", wire.ComputerCustodyClaim{Scope: waitingScope()})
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
	_, answer = r.call("computer.custody.clear", "clear-1", wire.ComputerCustodyClear{Scope: wrong})
	if answer.Status != "refused" || !marked(file) {
		t.Fatal("a clear of another challenge", answer.Status, said(answer.Code))
	}
	_, answer = r.call("computer.custody.clear", "clear-2", wire.ComputerCustodyClear{Scope: waitingScope(), Separate: true})
	if answer.Status != "done" || !marked(file) {
		t.Fatal("a separate check leaves the earlier mark", answer.Status, said(answer.Code))
	}
	_, answer = r.call("computer.custody.clear", "clear-3", wire.ComputerCustodyClear{Scope: waitingScope()})
	if answer.Status != "done" || file.saved.Flag("connectors.secureMcp.appVerificationPending") ||
		file.saved.Flag("setup.connect.outcomeUnknown") || len(r.claimed) != 1 {
		t.Fatal("clear", answer.Status, said(answer.Code))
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

type oneProof capability.VerificationProof

func (p oneProof) Proof(context.Context) (*capability.VerificationProof, error) {
	held := capability.VerificationProof(p)
	return &held, nil
}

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
}

func TestOnlyTheNamedRecoverySettlesAFailedSettlement(t *testing.T) {
	records, file := waiting(t, false)
	r := over(t, records, noProof{})
	// The key is saved and the write after it fails.
	r.keys.stored = func() { file.refuses = true }
	key := marker
	change := wire.ComputerCustodyConfigure{TunnelId: waitingTunnel, Key: &key}
	_, answer := r.call("computer.custody.configure", "configure-1", change)
	held := answer.Recovery
	if answer.Status != "unknown" || held == nil || held.TunnelId == nil || *held.TunnelId != waitingTunnel ||
		held.Generation != strconv.FormatUint(file.saved.Count("connectors.secureMcp.generation"), 10) ||
		held.Revision != strconv.FormatUint(file.saved.Count("revision"), 10) || held.Generation == held.Revision {
		t.Fatalf("a failed settlement: %s %s %+v", answer.Status, said(answer.Code), held)
	}
	file.refuses, r.keys.stored = false, nil
	other := "tunnel_other"
	named := func(change func(*wire.ComputerCustodyRecovery)) wire.ComputerCustodyConfigure {
		recovery := *held
		change(&recovery)
		return wire.ComputerCustodyConfigure{TunnelId: waitingTunnel, Key: &key,
			Setup: &wire.ComputerCustodySetup{Recovery: &recovery}}
	}
	for label, change := range map[string]func(*wire.ComputerCustodyRecovery){
		"generation":    func(r *wire.ComputerCustodyRecovery) { r.Generation = held.Revision },
		"revision":      func(r *wire.ComputerCustodyRecovery) { r.Revision = held.Generation },
		"tunnel":        func(r *wire.ComputerCustodyRecovery) { r.TunnelId = &other },
		"absent-tunnel": func(r *wire.ComputerCustodyRecovery) { r.TunnelId = nil },
	} {
		_, answer = r.call("computer.custody.configure", "named-"+label, named(change))
		if answer.Status != "refused" || answer.Recovery == nil || !file.saved.Flag("setup.connect.outcomeUnknown") {
			t.Fatal(label, answer.Status, said(answer.Code))
		}
	}
	_, answer = r.call("computer.custody.configure", "named-exactly", named(func(*wire.ComputerCustodyRecovery) {}))
	if answer.Status != "done" || answer.Recovery != nil || file.saved.Flag("setup.connect.outcomeUnknown") || len(r.keys.saved) != 1 {
		t.Fatal("the named settlement", answer.Status, said(answer.Code))
	}
}
