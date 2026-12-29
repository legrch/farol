//go:build darwin || linux

package engine

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// appName is the ChatGPT app the owner chose.
const appName = "Farol"

// attempt is the operation the window gives one connection check.
const attempt = "00000000-0000-4000-8000-0000000000d1"

// record is what the settings document says of a running connector.
type record struct {
	// folder is the approved folder the app is verified over.
	folder     string
	Computer   struct{ Generation uint64 }
	Connectors struct {
		SecureMcp struct {
			Generation uint64
			Runtime    struct{ RuntimeGeneration string }
			Challenge  *struct{ Value, ChallengeSha256 string }
			Attachment *struct{ RuntimeGeneration, ReceiptSha256 string }
		}
	}
}

func recorded(t *testing.T, document []byte) record {
	t.Helper()
	var held record
	must(t, json.Unmarshal(document, &held))
	return held
}

// app saves the app the connector is used from and returns what is recorded.
func (e *engine) app(operation, generation string) record {
	e.t.Helper()
	number, err := strconv.ParseUint(generation, 10, 64)
	must(e.t, err)
	_, document := e.change(operation, "selectApp", map[string]any{"name": appName, "tunnelId": saved.TunnelId, "connectorGeneration": number})
	held := recorded(e.t, document)
	held.folder = e.fx.folder
	return held
}

// scope is the app verification over the recorded connector.
func (r record) scope() wire.ComputerCustodyScope {
	name, workspace := appName, r.folder
	held := r.Connectors.SecureMcp
	return wire.ComputerCustodyScope{TunnelId: saved.TunnelId, ConnectorGeneration: strconv.FormatUint(held.Generation, 10),
		ComputerGeneration: strconv.FormatUint(r.Computer.Generation, 10), RuntimeGeneration: held.Runtime.RuntimeGeneration,
		ChallengeSha256: held.Challenge.ChallengeSha256, BuildId: buildID, WorkspaceId: &workspace, AppName: &name}
}

// selection is the connection check over the same connector.
func (r record) selection() wire.ComputerCheckPrepareRequest {
	scope, challenge := r.scope(), r.Connectors.SecureMcp.Challenge.Value
	return wire.ComputerCheckPrepareRequest{OperationId: attempt, Mode: "bootstrap", AppName: appName, Model: "temporary-instant",
		TunnelId: scope.TunnelId, WorkspaceId: scope.WorkspaceId, Challenge: &challenge, ChallengeDigest: scope.ChallengeSha256,
		ComputerGeneration: scope.ComputerGeneration, DocumentDigest: digest("document")}
}

// reads are the client's health and counters as the desktop hands them on.
func (e *engine) reads(binding wire.ComputerConnectorBinding) (wire.ComputerConnectorHealthRequest, wire.ComputerConnectorPollingRequest) {
	e.t.Helper()
	yes := true
	seen := e.observe(wire.ComputerTunnelObserve{Health: &yes, Polling: &yes})
	if seen.Health == nil || seen.Health.Snapshot == nil || seen.Polling == nil {
		e.t.Fatalf("the running client was not read: %+v", seen)
	}
	return wire.ComputerConnectorHealthRequest{Binding: binding, ExpectedInstanceId: seen.Health.ExpectedInstanceId, Snapshot: seen.Health.Snapshot},
		wire.ComputerConnectorPollingRequest{Binding: binding, Samples: seen.Polling.Samples}
}

// custody asks one step of the app verification.
func (e *engine) custody(method string, body any, operation string) wire.ComputerCustodyAnswer {
	e.t.Helper()
	return data[wire.ComputerCustodyAnswer](e.t, "ComputerCustodyAnswer", e.ok("computer.custody."+method, body, operation))
}

// The desktop reads and checks a connector that the engine opened, by the
// binding the window sees. After the owner's Stop and a new start the last
// binding, the check prepared over it and the verification asked over it give
// nothing, and the same calls over the new one do.
func TestTheDesktopReadsAndChecksOnlyTheConnectorThatRuns(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	fx.write(t, "workspace/status.txt", before)
	e := fx.start(t)
	e.approve(fx.workspace, "read")
	e.authority("verify-folder", wire.ComputerAuthorityChange{Command: `{"kind":"computer.verify-workspace","workspaceId":"` + fx.folder + `"}`,
		Verify: &wire.ComputerAuthorityVerify{WorkspaceId: fx.folder}})
	first := e.connect()
	old := first.opened.Endpoint.Binding
	stale := e.app("select-app", old.ConnectorGeneration)

	health, polling := e.reads(old)
	if seen := data[wire.ComputerConnectorHealthState](t, "ComputerConnectorHealthState",
		e.ok("computer.connector.health", health, "")); seen.State != "recent_transport" || !seen.LocalReady || seen.Binding != old {
		t.Fatalf("health: %+v", seen)
	}
	if seen := data[wire.ComputerConnectorPollingState](t, "ComputerConnectorPollingState",
		e.ok("computer.connector.polling", polling, "")); seen.State != "recent" || value(seen.Cycles) != "3" || value(seen.Errors) != "1" {
		t.Fatalf("polling: %+v", seen)
	}
	if seen := data[wire.ComputerConnectorVerificationState](t, "ComputerConnectorVerificationState",
		e.ok("computer.connector.verification", wire.ComputerConnectorVerificationQuery{Binding: old}, "")); seen.Receipt != nil {
		t.Fatalf("a proof before any check: %+v", seen.Receipt)
	}
	// A check that is prepared and not yet sent when the owner stops.
	e.ok("computer.check.claim", wire.ComputerCheckClaimRequest{OperationId: attempt, Fingerprint: digest("check")}, attempt)
	e.ok("computer.check.prepare", stale.selection(), "prepare")

	e.close(first, "stop")
	// The Stop settled that check, and no new one may begin without a connector.
	if seen := data[wire.ComputerCheckClaimResponse](t, "ComputerCheckClaimResponse",
		e.ok("computer.check.claim", wire.ComputerCheckClaimRequest{OperationId: attempt, Fingerprint: digest("check")}, attempt)); seen.First || seen.Phase != "refused_before_send" {
		t.Fatalf("the stopped check: %+v", seen)
	}
	const later = "00000000-0000-4000-8000-0000000000d3"
	if code := e.refused("computer.check.claim", wire.ComputerCheckClaimRequest{OperationId: later, Fingerprint: digest("check")}, later); code != "CONNECTION_CHECK_RUNTIME_NOT_RUNNING" {
		t.Fatal("a check without a connector:", code)
	}
	if got := e.starts("start", "again"); got != "done" {
		t.Fatal("the start after the Stop:", got)
	}
	second := e.joins()
	binding := second.opened.Endpoint.Binding
	if binding == old {
		t.Fatalf("the next connector has the binding of the last: %+v", binding)
	}

	for method, body := range map[string]any{"health": health, "polling": polling, "verification": wire.ComputerConnectorVerificationQuery{Binding: old}} {
		if code := e.refused("computer.connector."+method, body, ""); code == "" {
			t.Errorf("%s of the last binding was refused without a code", method)
		}
	}
	// Even what the new client reports is refused under the last binding.
	health, polling = e.reads(old)
	e.refused("computer.connector.health", health, "")
	e.refused("computer.connector.polling", polling, "")
	t.Log("the check of the last connector:", e.refused("computer.check.advance", wire.ComputerCheckAdvanceRequest{OperationId: attempt, Stage: "dispatch"}, "dispatch-stale"))
	if got := e.custody("claim", wire.ComputerCustodyClaim{Scope: stale.scope()}, "claim-stale"); got.Status != "refused" {
		t.Fatalf("a verification of the last connector was claimed: %s %s", got.Status, value(got.Code))
	}

	health, polling = e.reads(binding)
	e.ok("computer.connector.health", health, "")
	e.ok("computer.connector.polling", polling, "")
	now := e.app("select-app-again", binding.ConnectorGeneration)
	if got := e.custody("claim", wire.ComputerCustodyClaim{Scope: now.scope()}, "claim"); got.Status != "done" {
		t.Fatalf("claim: %s %s", got.Status, value(got.Code))
	}
	// The app calls the tool, once, with the challenge the message carried.
	second.ok("computer.connector.verify", wire.ComputerConnectorVerify{Challenge: now.Connectors.SecureMcp.Challenge.Value,
		WorkspaceId: fx.folder, CallId: second.callID()}, "")
	proof := data[wire.ComputerConnectorVerificationState](t, "ComputerConnectorVerificationState",
		e.ok("computer.connector.verification", wire.ComputerConnectorVerificationQuery{Binding: binding}, ""))
	if proof.Receipt == nil || proof.Receipt.Binding != binding || proof.Receipt.ChallengeSha256 != now.Connectors.SecureMcp.Challenge.ChallengeSha256 {
		t.Fatalf("the proof: %+v", proof)
	}
	scope := now.scope()
	attached := e.custody("attach", wire.ComputerCustodyAttach{Scope: &scope}, "attach")
	if attached.Status != "done" || attached.Evidence == nil || attached.Evidence.ReceiptSha256 != value(proof.ReceiptSha256) {
		t.Fatalf("attach: %s %s %+v", attached.Status, value(attached.Code), attached.Evidence)
	}
	e.close(second, "stop-again")
	e.stop(t)
}

// The explicit connection check over a connector the engine opened: claimed,
// prepared, sent once and confirmed by the tool call the message asked for.
func TestAConnectionCheckIsSentOnceAndConfirmed(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	e := fx.start(t)
	e.approve(fx.workspace, "read")
	c := e.connect()
	if code := e.refused("computer.check.claim", wire.ComputerCheckClaimRequest{OperationId: attempt, Fingerprint: digest("check")}, attempt); code != "CONNECTOR_APP_TARGET_REQUIRED" {
		t.Fatal("a check without an app:", code)
	}
	now := e.app("select-app", c.opened.Endpoint.Binding.ConnectorGeneration)
	if first := data[wire.ComputerCheckClaimResponse](t, "ComputerCheckClaimResponse",
		e.ok("computer.check.claim", wire.ComputerCheckClaimRequest{OperationId: attempt, Fingerprint: digest("check")}, attempt)); !first.First {
		t.Fatalf("claim: %+v", first)
	}
	if prepared := data[wire.ComputerCheckPrepareResponse](t, "ComputerCheckPrepareResponse",
		e.ok("computer.check.prepare", now.selection(), "prepare")); value(prepared.WorkspaceId) != value(now.scope().WorkspaceId) {
		t.Fatalf("the folder of the check: %+v", prepared)
	}
	advance := func(stage string) wire.ComputerCheckAdvanceResponse {
		t.Helper()
		return data[wire.ComputerCheckAdvanceResponse](t, "ComputerCheckAdvanceResponse",
			e.ok("computer.check.advance", wire.ComputerCheckAdvanceRequest{OperationId: attempt, Stage: stage}, "advance-"+stage))
	}
	if sent := advance("dispatch"); !sent.SendAuthorized {
		t.Fatalf("dispatch: %+v", sent)
	}
	advance("sent")
	c.ok("computer.connector.verify", wire.ComputerConnectorVerify{Challenge: now.Connectors.SecureMcp.Challenge.Value,
		WorkspaceId: fx.folder, CallId: c.callID()}, "")
	// Nothing asks for the end: the engine finds the receipt by itself.
	if done := e.settled(attempt); done.Phase != "verified" || done.ReceiptDigest == nil {
		t.Fatalf("settled: %+v", done)
	}
	e.refused("computer.check.advance", wire.ComputerCheckAdvanceRequest{OperationId: attempt, Stage: "dispatch"}, "dispatch-again")
	if seen := data[wire.ComputerCheckObserveResponse](t, "ComputerCheckObserveResponse",
		e.ok("computer.check.observe", wire.ComputerCheckObserveRequest{OperationId: attempt}, "")); seen.Phase != "verified" {
		t.Fatalf("observed: %+v", seen)
	}
	e.close(c, "stop")
	e.stop(t)
}

// A running connector answers the challenge it was started with and no other, and
// only a start writes one: the desktop can put no other into the settings, so the
// saved one stays the one that is answered.
func TestOnlyTheChallengeOfTheStartIsAnswered(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	e := fx.start(t)
	e.approve(fx.workspace, "read")
	c := e.connect()
	own := e.app("select-app", c.opened.Endpoint.Binding.ConnectorGeneration)
	const later = "00000000-0000-4000-8000-0000000000e1"
	if held := e.unchallenged("challenge-later", own, later); *held.Connectors.SecureMcp.Challenge != *own.Connectors.SecureMcp.Challenge {
		t.Fatalf("the saved challenge moved: %+v", held.Connectors.SecureMcp.Challenge)
	}
	verify := func(challenge string) wire.ComputerConnectorVerify {
		return wire.ComputerConnectorVerify{Challenge: challenge, WorkspaceId: fx.folder, CallId: c.callID()}
	}
	c.refused("computer.connector.verify", verify(later), "")
	c.refused("computer.connector.verify", verify(later), "")
	// Its own is answered, and a check may begin over the proof.
	c.ok("computer.connector.verify", verify(own.Connectors.SecureMcp.Challenge.Value), "")
	if first := data[wire.ComputerCheckClaimResponse](t, "ComputerCheckClaimResponse",
		e.ok("computer.check.claim", wire.ComputerCheckClaimRequest{OperationId: attempt, Fingerprint: digest("check")}, attempt)); !first.First {
		t.Fatalf("claim: %+v", first)
	}
	e.close(c, "stop")
	e.stop(t)
}

// unchallenged asks, as the desktop, for another challenge of the running start. It
// is refused, and what the settings then hold is returned.
func (e *engine) unchallenged(operation string, of record, challenge string) record {
	e.t.Helper()
	input, err := json.Marshal(map[string]any{"challenge": challenge, "runtimeGeneration": of.Connectors.SecureMcp.Runtime.RuntimeGeneration,
		"computerGeneration": of.Computer.Generation, "buildId": buildID})
	must(e.t, err)
	answer := data[wire.SettingsDocumentAnswer](e.t, "SettingsDocumentAnswer", e.ok("computer.settings.document.change",
		wire.SettingsDocumentChange{Kind: "prepareChallenge", Now: "2026-12-23T00:00:00.000Z", Input: string(input)}, operation))
	if answer.Status != "refused" || value(answer.Code) != "SETTINGS_INPUT_INVALID" || answer.State.Document == nil {
		e.t.Fatalf("%s: %s %s", operation, answer.Status, value(answer.Code))
	}
	document, err := base64.StdEncoding.DecodeString(*answer.State.Document)
	must(e.t, err)
	return recorded(e.t, document)
}

// fullCheck begins one, naming the app the window shows unless it is empty.
func fullCheck(id, app string) wire.ChatCheckBegin {
	begin := wire.ChatCheckBegin{OperationId: id, Test: "deep", Unread: false}
	if app != "" {
		begin.AppName = &app
	}
	return begin
}

// A Full check is refused by its first cause before anything of it is stored, so
// the same click begins once the connector can carry it. It leaves the challenge
// of the start alone, so the next Ping begins, and it is not sent over a connector
// that stopped meanwhile.
func TestAFullCheckBeginsOnlyOverAConnectorThatCanCarryIt(t *testing.T) {
	t.Parallel()
	const full, next = "00000000-0000-4000-8000-0000000000f1", "00000000-0000-4000-8000-0000000000f2"
	fx := newFixture(t)
	e := fx.start(t)
	e.ok("chat.operation.recover", wire.ChatOperationRecover{Deep: true}, "recover-checks")
	e.approve(fx.workspace, "read")
	held := func(id string) *wire.ChatOperationRecord {
		return data[wire.ChatOperationFound](t, "ChatOperationFound", e.ok("chat.operation.read", wire.ChatOperationRead{Attempt: &id}, "")).Record
	}
	refused := func(operation, id, app, want string) {
		t.Helper()
		if code := e.refused("chat.check.begin", fullCheck(id, app), operation); code != want {
			t.Fatalf("%s: %s, not %s", operation, code, want)
		}
		if kept := held(id); kept != nil {
			t.Fatalf("%s left %+v", operation, kept)
		}
	}
	refused("without-a-tunnel", full, "", "CONNECTION_CHECK_CONNECTOR_NOT_SET_UP")
	c := e.connect()
	refused("without-an-app", full, "", "CONNECTOR_APP_TARGET_REQUIRED")
	before := e.app("select-app", c.opened.Endpoint.Binding.ConnectorGeneration)
	refused("with-another-app", full, "Another", "CONNECTOR_APP_VERIFICATION_STATE_CHANGED")

	begun := data[wire.ChatCheckBegun](t, "ChatCheckBegun", e.ok("chat.check.begin", fullCheck(full, ""), "begin"))
	if begun.Prompt == "" || begun.AppName != appName || held(full) == nil {
		t.Fatalf("the check is not stored: %+v", begun)
	}
	if got := data[wire.ChatCheckIntended](t, "ChatCheckIntended", e.ok("chat.check.intent", wire.ChatCheckIntent{OperationId: full}, "intent")); !got.Granted {
		t.Fatal("the Send of a check over a running connector")
	}
	e.ok("chat.check.finish", wire.ChatCheckFinish{OperationId: full, Phase: "submitted", Event: "click", DeltaCount: "0", ObservedCharacters: "0"}, "finish")
	if after := e.unchallenged("challenge-after", before, attempt); *after.Connectors.SecureMcp.Challenge != *before.Connectors.SecureMcp.Challenge {
		t.Fatalf("the check moved the challenge: %+v", after.Connectors.SecureMcp.Challenge)
	}
	if first := data[wire.ComputerCheckClaimResponse](t, "ComputerCheckClaimResponse",
		e.ok("computer.check.claim", wire.ComputerCheckClaimRequest{OperationId: attempt, Fingerprint: digest("check")}, attempt)); !first.First {
		t.Fatalf("the Ping after it: %+v", first)
	}

	e.ok("chat.check.begin", fullCheck(next, appName), "begin-next")
	e.close(c, "stop")
	if code := e.refused("chat.check.intent", wire.ChatCheckIntent{OperationId: next}, "intent-next"); code != "CONNECTION_CHECK_RUNTIME_NOT_RUNNING" {
		t.Fatal("a Send over a stopped connector:", code)
	}
	unsent := "CHATGPT_SUBMIT_UNAVAILABLE"
	e.ok("chat.check.finish", wire.ChatCheckFinish{OperationId: next, Phase: "not_attempted", Event: unsent, DeltaCount: "0", ObservedCharacters: "0"}, "finish-next")
	e.stop(t)
}

// usedChallenges are the ways the one challenge of a start is used without a
// proof. The settings hold the challenge all the same.
var usedChallenges = map[string]func(e *engine, c *connector, now record){
	// The message was sent and ChatGPT never called the tool.
	"a message nobody answered": func(e *engine, _ *connector, now record) {
		if sent := e.armed(attempt, now.selection()); !sent.SendAuthorized {
			e.t.Fatalf("dispatch: %+v", sent)
		}
		e.ok("computer.check.advance", wire.ComputerCheckAdvanceRequest{OperationId: attempt, Stage: "sent"}, "advance-sent")
	},
	// The folder is away while ChatGPT calls the tool.
	"a call that failed": func(e *engine, c *connector, now record) {
		away := e.fx.workspace + ".away"
		must(e.t, os.Rename(e.fx.workspace, away))
		got := c.call("computer.connector.verify", wire.ComputerConnectorVerify{Challenge: now.Connectors.SecureMcp.Challenge.Value,
			WorkspaceId: e.fx.folder, CallId: c.callID()}, "")
		must(e.t, os.Rename(away, e.fx.workspace))
		if got.Status == "ok" {
			e.t.Fatalf("a folder that is away was read: %s", got.Data)
		}
		if got = e.call("computer.connector.verification", wire.ComputerConnectorVerificationQuery{Binding: c.opened.Endpoint.Binding}, ""); value(got.Code) != "COMPUTER_CONNECTOR_VERIFICATION_UNCONFIRMED" {
			e.t.Fatalf("the failed call: %s %s", got.Status, value(got.Code))
		}
	},
}

// Whatever used the challenge, no Ping begins and none is recorded, until the
// owner disconnects and connects again. A Full check begins all the same.
func TestAUsedChallengeBeginsNoCheckUntilTheConnectorStartsAgain(t *testing.T) {
	t.Parallel()
	for name, use := range usedChallenges {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fx := newFixture(t)
			e := fx.start(t)
			e.ok("chat.operation.recover", wire.ChatOperationRecover{Deep: true}, "recover-checks")
			e.approve(fx.workspace, "read")
			c := e.connect()
			now := e.app("select-app", c.opened.Endpoint.Binding.ConnectorGeneration)
			use(e, c, now)
			const later = "00000000-0000-4000-8000-0000000000e2"
			claim := wire.ComputerCheckClaimRequest{OperationId: later, Fingerprint: digest("check")}
			if code := e.refused("computer.check.claim", claim, later); code != "CONNECTION_CHECK_ALREADY_ATTEMPTED" {
				t.Fatal("a check with the used challenge:", code)
			}
			e.refused("computer.check.observe", wire.ComputerCheckObserveRequest{OperationId: later}, "")
			raw, err := os.ReadFile(filepath.Join(fx.state, "config.json"))
			must(t, err)
			if held := recorded(t, raw).Connectors.SecureMcp.Challenge; held == nil || held.Value != now.Connectors.SecureMcp.Challenge.Value {
				t.Fatalf("the settings no longer hold the challenge: %+v", held)
			}
			// A Full check carries no challenge, so it is what the owner can do next.
			const full = "00000000-0000-4000-8000-0000000000f3"
			e.ok("chat.check.begin", fullCheck(full, appName), "begin-full")
			if got := data[wire.ChatCheckIntended](t, "ChatCheckIntended", e.ok("chat.check.intent", wire.ChatCheckIntent{OperationId: full}, "intent-full")); !got.Granted {
				t.Fatal("the Send of a Full check over the used challenge")
			}
			e.ok("chat.check.finish", wire.ChatCheckFinish{OperationId: full, Phase: "submitted", Event: "click", DeltaCount: "0", ObservedCharacters: "0"}, "finish-full")
			e.close(c, "stop")
			if got := e.starts("start", "again"); got != "done" {
				t.Fatal("the start after the Stop:", got)
			}
			c = e.joins()
			if first := data[wire.ComputerCheckClaimResponse](t, "ComputerCheckClaimResponse", e.ok("computer.check.claim", claim, later)); !first.First {
				t.Fatalf("claim: %+v", first)
			}
			e.close(c, "stop-again")
			e.stop(t)
		})
	}
}

// The client ended and nothing has looked at it yet: a message would reach nobody.
// The check is refused, nothing is recorded or held, and so the lost connector is
// started again and carries the check.
func TestACheckOverAClientThatEndedStoresNothing(t *testing.T) {
	t.Parallel()
	_, e, _ := serving(t)
	e.ok("chat.operation.recover", wire.ChatOperationRecover{Deep: true}, "recover-checks")
	binding := e.session("")
	e.app("select-app", binding.ConnectorGeneration)
	health, _ := e.reads(binding)
	pid, err := strconv.Atoi(strings.TrimPrefix(health.ExpectedInstanceId, standInPrefix))
	must(t, err)
	must(t, syscall.Kill(pid, syscall.SIGKILL))
	until(t, "the end of the client", func() bool {
		exit := e.observe(wire.ComputerTunnelObserve{}).State.Exit
		return exit != nil && exit.Exited
	})
	claim := wire.ComputerCheckClaimRequest{OperationId: attempt, Fingerprint: digest("check")}
	if code := e.refused("computer.check.claim", claim, attempt); code != "CONNECTION_CHECK_RUNTIME_NOT_RUNNING" {
		t.Fatal("a check over a client that ended:", code)
	}
	if code := e.refused("chat.check.begin", fullCheck(attempt, appName), "begin-ended"); code != "CONNECTION_CHECK_RUNTIME_NOT_RUNNING" {
		t.Fatal("a Full check over a client that ended:", code)
	}
	e.refused("computer.check.observe", wire.ComputerCheckObserveRequest{OperationId: attempt}, "")
	if code := e.recoveryCode(1); code != "recovered_attachment_check_needed" {
		t.Fatal("the recovery:", code)
	}
	if first := data[wire.ComputerCheckClaimResponse](t, "ComputerCheckClaimResponse", e.ok("computer.check.claim", claim, attempt)); !first.First {
		t.Fatalf("claim: %+v", first)
	}
	e.end(t)
}

// claimed is a running engine and connector with a full check whose one Send was
// claimed, as the desktop has it when its message is out.
func claimed(t *testing.T) (*engine, *connector, record) {
	t.Helper()
	fx := newFixture(t)
	e := fx.start(t)
	e.approve(fx.workspace, "read")
	e.authority("verify-folder", wire.ComputerAuthorityChange{Command: `{"kind":"computer.verify-workspace","workspaceId":"` + fx.folder + `"}`,
		Verify: &wire.ComputerAuthorityVerify{WorkspaceId: fx.folder}})
	c := e.connect()
	now := e.app("select-app", c.opened.Endpoint.Binding.ConnectorGeneration)
	if got := e.custody("claim", wire.ComputerCustodyClaim{Scope: now.scope()}, "claim"); got.Status != "done" {
		t.Fatalf("claim: %s %s", got.Status, value(got.Code))
	}
	return e, c, now
}

// confirms starts the wait for the proof and returns its request. A change of the
// settings goes through meanwhile, and the wait goes on after it.
func (e *engine) confirms(now record) string {
	e.t.Helper()
	id := e.start("computer.custody.confirm", wire.ComputerCustodyConfirm{Scope: now.scope()}, "confirm")
	e.change("rail", "general", map[string]any{"openAtLaunch": "activity", "sidebarDefault": "rail", "activityDetail": "technical"})
	if answer, ended := e.pending[id]; ended {
		e.t.Fatalf("the wait ended at once: %+v", answer.Result)
	}
	return id
}

func (e *engine) confirmed(id string) wire.ComputerCustodyAnswer {
	e.t.Helper()
	return data[wire.ComputerCustodyAnswer](e.t, "ComputerCustodyAnswer", e.outcome(id))
}

// The engine waits for the proof by itself and records it.
func TestAClaimedCheckIsConfirmedOnceItsProofIsThere(t *testing.T) {
	t.Parallel()
	e, c, now := claimed(t)
	waiting := e.confirms(now)
	c.ok("computer.connector.verify", wire.ComputerConnectorVerify{Challenge: now.Connectors.SecureMcp.Challenge.Value,
		WorkspaceId: e.fx.folder, CallId: c.callID()}, "")
	answer := e.confirmed(waiting)
	if answer.Status != "done" || answer.Evidence == nil || answer.Evidence.ChallengeSha256 != now.scope().ChallengeSha256 {
		t.Fatalf("confirm: %s %s %+v", answer.Status, value(answer.Code), answer.Evidence)
	}
	e.close(c, "stop")
	e.stop(t)
}

// The wait lasts 45 s. The owner's Stop, a Quit and the end of the pipe each end
// it, and none of them waits for it.
func TestNothingWaitsForACheckThatIsBeingConfirmed(t *testing.T) {
	t.Parallel()
	const soon = 15 * time.Second
	within := func(t *testing.T, what string, begun time.Time) {
		t.Helper()
		if took := time.Since(begun); took > soon {
			t.Fatalf("%s took %s", what, took)
		}
	}
	unknown := func(t *testing.T, answer wire.ComputerCustodyAnswer) {
		t.Helper()
		if answer.Status != "unknown" || value(answer.Code) != "CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN" || answer.Evidence != nil {
			t.Fatalf("confirm: %s %s", answer.Status, value(answer.Code))
		}
	}
	t.Run("stop", func(t *testing.T) {
		t.Parallel()
		e, c, now := claimed(t)
		waiting, begun := e.confirms(now), time.Now()
		e.close(c, "stop")
		unknown(t, e.confirmed(waiting))
		within(t, "the Stop", begun)
		e.stop(t)
	})
	t.Run("quit", func(t *testing.T) {
		t.Parallel()
		e, _, now := claimed(t)
		e.confirms(now)
		begun := time.Now()
		// The retirement, its acknowledgement, the end of the pipe and the exit.
		e.stop(t)
		within(t, "the Quit", begun)
	})
	t.Run("pipe", func(t *testing.T) {
		t.Parallel()
		e, _, now := claimed(t)
		e.confirms(now)
		begun := time.Now()
		e.end(t)
		within(t, "the end of the engine", begun)
	})
}
