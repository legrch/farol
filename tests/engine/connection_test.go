//go:build darwin || linux

package engine

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// key is the connector key the owner saves, which only the engine holds.
var key = strings.Repeat("k", 32)

// saved is the tunnel and its key as the owner types them.
var saved = wire.ComputerConnectorConnect{
	TunnelId: "tunnel_" + strings.Repeat("a", 32),
	Key:      &key,
}

// push says what the desktop knows, which opens admission: no Quit, no Agent and
// where the app has what the client runs.
func (e *engine) push(client tunnel, quit bool) {
	e.t.Helper()
	e.pushed(client, quit, false)
}

// pushed is push, which also says whether a command of the window is served.
func (e *engine) pushed(client tunnel, quit, configuring bool) {
	e.t.Helper()
	e.recovers()
	e.pushes++
	applied := data[wire.ComputerDesktopFactsResponse](e.t, "ComputerDesktopFactsResponse",
		e.ok("computer.desktop.facts", wire.ComputerDesktopFactsRequest{
			Counter:     strconv.Itoa(e.pushes),
			Quit:        quit,
			Configuring: configuring,
			Fresh:       e.fresh,
			Resources: &wire.ComputerDesktopResources{
				Executable: client.executable.Path,
				Directory:  filepath.Join(e.fx.root, "tmp"),
				Home:       &client.host.Home,
				Temp:       &client.host.Temp,
				Client:     &client.executable,
			},
		}, "push-"+strconv.Itoa(e.pushes)))
	if !applied.Applied {
		e.t.Fatal("the facts were not taken")
	}
}

// recovers is the desktop's one recovery of an engine, before which no connector
// starts. Without an open registry it concludes and answers no state.
func (e *engine) recovers() {
	e.t.Helper()
	if !e.recovered {
		e.recovered = true
		e.call("task.context.recover", wire.Empty{}, "recover")
	}
}

func deadline() string {
	return strconv.FormatInt(time.Now().Add(5*time.Second).UnixMilli(), 10)
}

// connection is what the window sees of the connector now.
func (e *engine) connection() wire.ComputerConnectorObserved {
	e.t.Helper()
	return data[wire.ComputerConnectorObserved](e.t, "ComputerConnectorObserved",
		e.ok("computer.connector.observe", wire.ComputerConnectorObserve{
			After:          "0",
			DeadlineMillis: deadline(),
		}, ""))
}

// session is the binding of the open session, or of the last one where ended
// says why it was closed.
func (e *engine) session(ended string) wire.ComputerConnectorBinding {
	e.t.Helper()
	seen := e.connection()
	held := seen.Session
	if held == nil || held.Open != (ended == "") || held.Open != seen.Running || value(held.Ended) != ended {
		e.t.Fatalf("the session, wanted ended %q: %+v of %+v", ended, held, seen)
	}
	return held.Binding
}

// choose saves the client, as the desktop does once it probed one.
func (e *engine) choose(client tunnel) {
	e.t.Helper()
	e.change("choose-client", "selectClient", map[string]any{
		"executablePath":   client.executable.Path,
		"executableSha256": client.executable.Sha256,
		"version":          "1.0.0",
		"protocol":         "openai-tunnel-client/v1",
	})
}

// shownConnect binds each submission to the settings visible before dispatch.
func (e *engine) shownConnect(input wire.ComputerConnectorConnect) wire.ComputerConnectorConnect {
	e.t.Helper()
	var window struct {
		Revision uint64
		Computer struct {
			ComputerID string
		}
	}
	must(e.t, json.Unmarshal(e.fx.saved(e.t), &window))
	input.Revision = strconv.FormatUint(window.Revision, 10)
	input.ComputerId = window.Computer.ComputerID
	return input
}

// connects saves the key and starts the connector as the owner's button does.
func (e *engine) connects(operation string) wire.ComputerConnectorConnect {
	e.t.Helper()
	input := e.shownConnect(saved)
	made := data[wire.ComputerConnectorConnected](e.t, "ComputerConnectorConnected", e.ok("computer.connector.connect", input, operation))
	if made.Status != "done" || made.Step != "complete" || made.Polling == nil || made.CheckedRuntime == nil {
		e.t.Fatalf("connect: %s at %s: %s %+v", made.Status, made.Step, value(made.Code), made.Attempt)
	}
	return input
}

// starts asks one start or repair.
func (e *engine) starts(kind, operation string) string {
	e.t.Helper()
	made := data[wire.ComputerConnectorStarted](e.t, "ComputerConnectorStarted",
		e.ok("computer.connector.start", wire.ComputerConnectorStart{Kind: kind}, operation))
	return strings.TrimSpace(made.Status + " " + value(made.Code))
}

// runs are the addresses of the clients that ran, in their order.
func (fx *fixture) runs(t *testing.T) []string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(fx.home, "tunnel-client.log"))
	if os.IsNotExist(err) {
		return nil
	}
	must(t, err)
	var addresses []string
	for line := range strings.Lines(string(raw)) {
		if address, listens := strings.CutPrefix(strings.TrimSpace(line), "listens "); listens {
			addresses = append(addresses, address)
		}
	}
	return addresses
}

// A disposable core and its stand-in client. No window, live account or external verification.
func TestOneWindowConnectDiscoversSavesStartsAndChecks(t *testing.T) {
	fx := newFixture(t)
	client := fx.standIn(t)
	e := fx.start(t)
	e.approve(fx.workspace, "read")
	e.push(client, false)
	ask := func(input wire.ComputerConnectorConnect, operation string) wire.ComputerConnectorConnected {
		return data[wire.ComputerConnectorConnected](t, "ComputerConnectorConnected", e.ok("computer.connector.connect", e.shownConnect(input), operation))
	}
	for _, row := range []struct {
		name        string
		step        string
		credentials string
		connection  string
		recovery    string
	}{
		{"first", "complete", "saved", "connected", "cleared"},
		{"check", "saved-complete", "not-started", "connected", "kept"},
		{"replace", "complete", "saved", "connected", "cleared"},
	} {
		input := saved
		if row.credentials == "not-started" {
			input.Key = nil
		}
		result := ask(input, row.name)
		if result.Status != "done" || result.Step != row.step || result.Credentials != row.credentials ||
			result.Connection != row.connection || result.RecoveryDisposition != row.recovery ||
			result.Polling == nil || result.CheckedRuntime == nil || result.CheckedComputer == nil || *result.CheckedComputer == "0" {
			t.Fatalf("%s: %s %s %s %s %s %s", row.name, result.Status, result.Step, value(result.Code), result.Credentials, result.Connection, result.RecoveryDisposition)
		}
		seen := e.connection()
		if value(seen.Step) != "complete" || value(seen.Outcome) != "done" || value(seen.RuntimeGeneration) != *result.CheckedRuntime {
			t.Fatal("observation did not confirm the runtime checked")
		}
	}
	if len(fx.contracts(t)) != 2 {
		t.Fatal("the check restarted a current runtime")
	}
}

// The owner's button saves the key and starts the client, once: a repeated
// request runs nothing. The owner's Stop ends it, and a start brings it back.
func TestTheOwnersConnectionStartsStopsAndStartsAgain(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	client := fx.standIn(t)
	e := fx.start(t)
	if got := e.starts("start", "early"); got != "refused AUTHORITY_CHANGE_IN_PROGRESS" {
		t.Fatal("a start before the desktop said anything:", got)
	}
	e.approve(fx.workspace, "read")
	if seen := e.connection(); seen.Session != nil {
		t.Fatalf("a session before any start: %+v", seen.Session)
	}
	e.choose(client)
	keyless := data[wire.ComputerConnectorConnected](t, "ComputerConnectorConnected",
		e.ok("computer.connector.connect", e.shownConnect(wire.ComputerConnectorConnect{TunnelId: saved.TunnelId}), "keyless"))
	if keyless.Status != "refused" || value(keyless.Code) != "CONNECTOR_SETUP_BINDING_CHANGED" || len(fx.contracts(t)) != 0 {
		t.Fatalf("a connect without a saved key: %s %s", keyless.Status, value(keyless.Code))
	}
	sent := e.connects("connect")
	first := e.session("")
	if seen := e.connection(); !seen.Running || seen.Unresolved || seen.Busy || seen.Reserved || seen.RuntimeGeneration == nil {
		t.Fatalf("after the start: %+v", seen)
	}
	if again := e.call("computer.connector.connect", sent, "connect"); again.Status != "unknown" {
		t.Fatalf("a repeated request: %s %s", again.Status, value(again.Code))
	}
	if got := e.starts("start", "beside"); got != "refused CONNECTOR_ALREADY_RUNNING" {
		t.Fatal("a start beside a running client:", got)
	}
	if ran := fx.runs(t); len(ran) != 1 {
		t.Fatalf("the client ran %d times", len(ran))
	}
	stopped := data[wire.ComputerConnectorStopped](t, "ComputerConnectorStopped",
		e.ok("computer.connector.stop", wire.ComputerConnectorStop{Kind: "owner"}, "stop"))
	if stopped.Status != "done" {
		t.Fatalf("stop: %s %s", stopped.Status, value(stopped.Code))
	}
	gone(t, fx.runs(t)[0])
	if ended := e.session("owner"); ended != first {
		t.Fatalf("the stopped session: %+v, opened as %+v", ended, first)
	}
	if got := e.starts("start", "again"); got != "done" {
		t.Fatal("the start after the Stop:", got)
	}
	if second := e.session(""); second == first {
		t.Fatalf("the next connector has the binding of the last: %+v", second)
	}
	if ran := fx.runs(t); len(ran) != 2 {
		t.Fatalf("the client ran %d times", len(ran))
	}
	e.end(t)
	gone(t, fx.runs(t)[1])
	// Its own file is all that holds the key: no log, record or receipt of the
	// run, and nothing the client was given.
	if holders := fx.holding(t, key); len(holders) != 1 || filepath.Base(holders[0]) != "control-plane-api-key" {
		t.Fatalf("the key is in %q", holders)
	}
}

// holding names the files of the whole fixture that hold the text, also as
// base64. The key's private folder is beside the state directory.
func (fx *fixture) holding(t *testing.T, text string) (files []string) {
	t.Helper()
	encoded := base64.StdEncoding.EncodeToString([]byte(text))
	must(t, filepath.WalkDir(fx.root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() {
			return err
		}
		raw, err := os.ReadFile(path)
		if strings.Contains(string(raw), text) || strings.Contains(string(raw), encoded) {
			files = append(files, path)
		}
		return err
	}))
	return files
}

// The Mac sleeps and wakes around a change: it is made once, and the wake starts
// nothing by itself.
func TestAChangeOutlivesASleep(t *testing.T) {
	t.Parallel()
	fx, e, _ := serving(t)

	signal := func(kind string) {
		if told := data[wire.ComputerConnectorSignalled](t, "ComputerConnectorSignalled",
			e.ok("computer.connector.signal", wire.ComputerConnectorSignal{Kind: kind}, kind)); told.Status != "done" {
			t.Fatal(kind, told.Status)
		}
	}
	changing := e.start("computer.authority.change", fx.takeAway(), "take-away")
	signal("sleep")
	made := e.changed(e.outcome(changing))
	signal("wake")
	if made.Status != "done" || !made.Stopped {
		t.Fatalf("the change: %s %s", made.Status, value(made.Code))
	}
	gone(t, fx.runs(t)[0])
	e.session("change")
	if seen := e.connection(); seen.Running || seen.Starting || len(fx.runs(t)) != 1 {
		t.Fatalf("after the wake: %+v", seen)
	}
	e.end(t)
}

// The owner's health check samples the ready runtime of the present settings and
// no other, and none once the owner stopped it.
func TestAHealthCheckIsOfTheRunningConnectorAlone(t *testing.T) {
	t.Parallel()
	_, e, _ := serving(t)
	yes := true
	check := func(runtime string) wire.ComputerTunnelObserve {
		return wire.ComputerTunnelObserve{
			Ready:   &runtime,
			Polling: &yes,
		}
	}
	running := value(e.connection().RuntimeGeneration)
	seen := e.observe(check(running))
	if seen.Ready == nil || !*seen.Ready || value(seen.Verdict) != "healthy" || seen.Polling == nil || seen.Polling.RuntimeGeneration != running {
		t.Fatalf("the running connector: %+v", seen)
	}
	if other := e.call("computer.tunnel.observe", check("other"), ""); other.Status != "refused" || value(other.Code) != "CONNECTOR_APP_VERIFICATION_STATE_CHANGED" {
		t.Fatalf("another runtime: %s %s", other.Status, value(other.Code))
	}
	e.ok("computer.connector.stop", wire.ComputerConnectorStop{Kind: "owner"}, "stop")
	if stopped := e.call("computer.tunnel.observe", check(running), ""); stopped.Status != "refused" || value(stopped.Code) != "CONNECTOR_APP_VERIFICATION_NOT_READY" {
		t.Fatalf("the stopped connector: %s %s", stopped.Status, value(stopped.Code))
	}
	e.end(t)
}

// The owner's health check finds the client gone while it still holds the
// connector, as the window asks it: the loss is followed up once the command was
// answered, and not only by the timer of the supervision.
func TestALossThatTheOwnersCheckFoundIsFollowedUpAtOnce(t *testing.T) {
	t.Parallel()
	fx, e, client := serving(t)
	first := e.session("")
	health, _ := e.reads(first)
	pid, err := strconv.Atoi(strings.TrimPrefix(health.ExpectedInstanceId, standInPrefix))
	must(t, err)
	// The recovery that follows finds no client to run.
	must(t, os.Rename(client.executable.Path, client.executable.Path+".away"))
	e.pushed(client, false, true)
	held := data[wire.ComputerAuthorityHeld](t, "ComputerAuthorityHeld",
		e.ok("computer.authority.hold", wire.ComputerAuthorityHold{Kind: "check"}, "hold"))
	if held.Status != "done" {
		t.Fatalf("the hold: %s %s", held.Status, value(held.Code))
	}
	running, yes := value(e.connection().RuntimeGeneration), true
	must(t, syscall.Kill(pid, syscall.SIGKILL))
	gone(t, fx.runs(t)[0])
	until(t, "the check that finds the exit", func() bool {
		found := e.call("computer.tunnel.observe", wire.ComputerTunnelObserve{
			Ready:   &running,
			Polling: &yes,
		}, "")
		return found.Status == "unavailable" && value(found.Code) == "CONNECTOR_TUNNEL_EXITED"
	})
	if seen := e.connection().Session; seen == nil || !seen.Open {
		t.Fatalf("under the check: %+v", seen)
	}
	e.ok("computer.authority.release", wire.ComputerAuthorityRelease{Id: *held.Id}, "release")
	e.pushed(client, false, false)
	e.ok("computer.resume.signal", wire.ComputerResumeSignal{Kind: "answered"}, "answered")
	for over := time.Now(); ; time.Sleep(20 * time.Millisecond) {
		if seen := e.connection(); !seen.Running && !seen.Starting && seen.Session != nil && !seen.Session.Open {
			break
		}
		// The timer's next look may be thirty seconds away.
		if time.Since(over) > 10*time.Second {
			t.Fatalf("the loss was not followed up: %+v", e.connection())
		}
	}
	if ended := e.session("lost"); ended != first {
		t.Fatalf("the lost session: %+v, opened as %+v", ended, first)
	}
	e.end(t)
}

// The client is killed: the next look at the transport closes its session as
// lost. The recovery that follows finds no client to run, so nothing takes that
// session's place until the owner starts the connector again.
func TestAKilledClientsSessionIsToldAsLost(t *testing.T) {
	t.Parallel()
	fx, e, client := serving(t)
	first := e.session("")
	health, _ := e.reads(first)
	pid, err := strconv.Atoi(strings.TrimPrefix(health.ExpectedInstanceId, standInPrefix))
	must(t, err)
	away := client.executable.Path + ".away"
	must(t, os.Rename(client.executable.Path, away))
	must(t, syscall.Kill(pid, syscall.SIGKILL))
	gone(t, fx.runs(t)[0])
	for deadline, number := time.Now().Add(answerBound), 0; ; number++ {
		e.ok("computer.connector.signal", wire.ComputerConnectorSignal{Kind: "sample"}, "sample-"+strconv.Itoa(number))
		if seen := e.connection(); !seen.Running && !seen.Starting && seen.Session != nil && !seen.Session.Open {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the lost client: %+v", e.connection())
		}
		time.Sleep(20 * time.Millisecond)
	}
	if ended := e.session("lost"); ended != first || len(fx.runs(t)) != 1 {
		t.Fatalf("the lost session: %+v, opened as %+v", ended, first)
	}
	must(t, os.Rename(away, client.executable.Path))
	if got := e.starts("start", "again"); got != "done" {
		t.Fatal("the owner's start after the loss:", got)
	}
	if next := e.session(""); next == first {
		t.Fatalf("the next connector has the binding of the lost one: %+v", next)
	}
	e.refused("computer.connector.health", health, "")
	e.end(t)
}

// The engine that follows a killed one has a fresh session: it owned no tunnel
// before it. A start whose doctor fails leaves its connector session open with
// no tunnel, and the repair halts that session without the ordinary Stop of the
// client. The endpoint's directory goes with the session all the same.
func TestARepairInAFreshSessionTakesTheEndpointsDirectory(t *testing.T) {
	t.Parallel()
	fx, e, client := serving(t)
	e.kill(t)
	gone(t, fx.runs(t)[0])

	next := fx.start(t)
	next.publish("publish-next")
	next.push(client, false)
	if resumed := next.resumes("launch", false); resumed.Status != "done" || value(resumed.Outcome) != "skipped" {
		t.Fatalf("the launch after a kill: %s %s", resumed.Status, value(resumed.Outcome))
	}
	sick := filepath.Join(fx.home, sickName)
	must(t, os.WriteFile(sick, nil, 0600))
	if got := next.starts("start", "owner"); got == "done" {
		t.Fatal("the start over a failing doctor:", got)
	}
	contracts := fx.contracts(t)
	private := filepath.Dir(contracts[len(contracts)-1])
	_, err := os.Lstat(private)
	must(t, err)
	must(t, os.Remove(sick))
	if got := next.starts("repair", "again"); got != "done" {
		t.Fatal("the repair:", got)
	}
	if _, err := os.Lstat(private); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("the halted session's directory stayed", private, err)
	}
	next.end(t)
}

// serving is a run whose connector serves one approved folder.
func serving(t *testing.T) (*fixture, *engine, tunnel) {
	t.Helper()
	fx := newFixture(t)
	client := fx.standIn(t)
	e := fx.start(t)
	e.approve(fx.workspace, "write")
	e.push(client, false)
	e.choose(client)
	e.connects("connect")
	return fx, e, client
}

// takeAway removes the approved folder as the owner's command does.
func (fx *fixture) takeAway() wire.ComputerAuthorityChange {
	return wire.ComputerAuthorityChange{Command: `{"kind":"computer.remove-workspace","workspaceId":"` + fx.folder + `"}`,
		Change: &wire.SettingsDocumentChange{
			Kind:  "remove",
			Now:   "2026-12-23T00:00:00.000Z",
			Input: `{"workspaceId":"` + fx.folder + `"}`,
		}}
}

// saved is config.json as it is on the disk, nil where there is none.
func (fx *fixture) saved(t *testing.T) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(fx.state, "config.json"))
	if os.IsNotExist(err) {
		return nil
	}
	must(t, err)
	return raw
}

// command is a change of the authority by the command of that kind.
func command(kind, change string, input map[string]any, members ...string) wire.ComputerAuthorityChange {
	named := map[string]any{"kind": kind}
	for _, member := range members {
		named[member] = input[member]
	}
	encoded := func(value any) string {
		raw, err := json.Marshal(value)
		if err != nil {
			panic(err)
		}
		return string(raw)
	}
	return wire.ComputerAuthorityChange{Command: encoded(named),
		Change: &wire.SettingsDocumentChange{
			Kind:  change,
			Now:   "2026-12-23T00:00:00.000Z",
			Input: encoded(input),
		}}
}

// codexSchema is the generated schema that the tests of the check read.
const codexSchema = "../../apps/engine/modules/task/infra/clients/probe/testdata/schema.json"

// codexAt is the owner's choice of that Codex, a script below the fixture's root that
// says a version and copies a schema. Nothing here is evidence of a real one.
func (fx *fixture) codexAt(t *testing.T, name string) wire.ComputerAuthorityChange {
	t.Helper()
	directory := filepath.Join(fx.root, "codex", name)
	path := filepath.Join(directory, "codex")
	if _, err := os.Lstat(path); err != nil {
		raw, err := os.ReadFile(codexSchema)
		must(t, err)
		var schema map[string]json.RawMessage
		must(t, json.Unmarshal(raw, &schema))
		for name, text := range schema {
			file := filepath.Join(directory, "schema", name)
			must(t, os.MkdirAll(filepath.Dir(file), 0o700))
			must(t, os.WriteFile(file, text, 0o600))
		}
		script := `#!/bin/sh
case "$*" in
--version) echo 'codex-cli 1.2.3' ;;
"app-server generate-json-schema --experimental --out "*) cp -R '` + filepath.Join(directory, "schema") + `' "$5" ;;
*) exit 64 ;;
esac
`
		// No child that is being started may hold it open for writing.
		syscall.ForkLock.RLock()
		err = os.WriteFile(path, []byte(script), 0o700)
		syscall.ForkLock.RUnlock()
		must(t, err)
	}
	return wire.ComputerAuthorityChange{
		Command: `{"kind":"host.select-codex"}`,
		Codex:   &wire.ComputerAuthorityCodex{Path: &path},
	}
}

func (fx *fixture) codexChoice(t *testing.T) wire.ComputerAuthorityChange {
	t.Helper()
	return fx.codexAt(t, "chosen")
}

// breaksCodex has every later check of that Codex fail.
func (fx *fixture) breaksCodex(t *testing.T, name string) {
	t.Helper()
	fx.codexAt(t, name)
	must(t, os.RemoveAll(filepath.Join(fx.root, "codex", name, "schema")))
}

func (e *engine) changed(outcome wire.Outcome) wire.ComputerAuthorityChanged {
	e.t.Helper()
	return data[wire.ComputerAuthorityChanged](e.t, "ComputerAuthorityChanged", outcome)
}

// begun waits for the client of that number to run.
func (fx *fixture) begun(t *testing.T, number int) string {
	t.Helper()
	for deadline := time.Now().Add(answerBound); ; time.Sleep(5 * time.Millisecond) {
		if ran := fx.runs(t); len(ran) >= number {
			return ran[number-1]
		}
		if time.Now().After(deadline) {
			t.Fatal("the client did not run")
		}
	}
}

// The answer of a change is lost: the window reads the settings again and never
// sends it twice. What it stopped stays stopped until the owner starts it.
func TestALostAnswerOfAChangeIsReadAndNeverRepeated(t *testing.T) {
	t.Parallel()
	fx, e, _ := serving(t)
	lost := e.start("computer.authority.change", fx.takeAway(), "take-away")
	// Both are served beside each other: one of them is the change, whichever
	// came first, and the other one is told as unknown.
	first, again := e.call("computer.authority.change", fx.takeAway(), "take-away"), e.outcome(lost)
	if again.Status == "ok" {
		first, again = again, first
	}
	if again.Status != "unknown" {
		t.Fatalf("the same change once more: %s %s", again.Status, value(again.Code))
	}
	made := e.changed(first)
	// A removal writes no stopped settings of its own.
	if made.Status != "done" || !made.Stopped || made.Recorded {
		t.Fatalf("the change: %s %s, stopped %t, recorded %t", made.Status, value(made.Code), made.Stopped, made.Recorded)
	}
	gone(t, fx.runs(t)[0])
	if seen := e.connection(); seen.Running || seen.Starting || seen.Unresolved || seen.Reserved || seen.Busy {
		t.Fatalf("after the change: %+v", seen)
	}
	now, err := base64.StdEncoding.DecodeString(value(made.State.Document))
	if must(t, err); len(now) == 0 || strings.Contains(string(now), fx.workspace) {
		t.Fatal("the folder is still approved")
	}
	if ran := fx.runs(t); len(ran) != 1 {
		t.Fatalf("the client ran %d times", len(ran))
	}
	e.end(t)
}

// A start is under way as the owner takes the folder away: the change is
// refused, and once the start is over it stops what the start served.
func TestAFolderTakenAwayDuringAStartIsServedByNoLaterStart(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	client := fx.standIn(t)
	e := fx.start(t)
	e.approve(fx.workspace, "write")
	e.push(client, false)
	e.choose(client)
	hold := fx.write(t, filepath.Join("home", holdName), "")
	connecting := e.start("computer.connector.connect", e.shownConnect(saved), "connect")
	first := fx.begun(t, 1)
	during := e.changed(e.ok("computer.authority.change", fx.takeAway(), "during"))
	if during.Status != "refused" || during.Stopped {
		t.Fatalf("a change during a start: %s %s", during.Status, value(during.Code))
	}
	must(t, os.Remove(hold))
	if made := data[wire.ComputerConnectorConnected](t, "ComputerConnectorConnected", e.outcome(connecting)); made.Status != "done" {
		t.Fatalf("the start: %s %s", made.Status, value(made.Code))
	}
	after := e.changed(e.ok("computer.authority.change", fx.takeAway(), "after"))
	if after.Status != "done" || !after.Stopped {
		t.Fatalf("the change after the start: %s %s", after.Status, value(after.Code))
	}
	gone(t, first)
	e.end(t)
}

// The owner's Stop wins over a start under way, which starts nothing more.
func TestTheOwnersStopEndsAStartUnderWay(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	client := fx.standIn(t)
	e := fx.start(t)
	e.approve(fx.workspace, "read")
	e.push(client, false)
	e.choose(client)
	hold := fx.write(t, filepath.Join("home", holdName), "")
	connecting := e.start("computer.connector.connect", e.shownConnect(saved), "connect")
	first := fx.begun(t, 1)
	stopped := data[wire.ComputerConnectorStopped](t, "ComputerConnectorStopped",
		e.ok("computer.connector.stop", wire.ComputerConnectorStop{Kind: "owner"}, "stop"))
	if stopped.Status != "done" {
		t.Fatalf("the stop: %s %s", stopped.Status, value(stopped.Code))
	}
	gone(t, first)
	must(t, os.Remove(hold))
	if made := data[wire.ComputerConnectorConnected](t, "ComputerConnectorConnected", e.outcome(connecting)); made.Status == "done" {
		t.Fatal("the withdrawn start is told as done")
	}
	if seen := e.connection(); seen.Running || seen.Unresolved {
		t.Fatalf("after the stop: %+v", seen)
	}
	if got := e.starts("start", "again"); got != "done" {
		t.Fatal("a start after the stop:", got)
	}
	e.end(t)
}

// The engine dies while it serves and while the desktop holds the authority: the
// client dies with it, and the next engine starts closed and resumes nothing
// until the desktop has spoken.
func TestTheNextEngineAfterAKillIsClosedUntilTheDesktopSpeaks(t *testing.T) {
	t.Parallel()
	fx, e, client := serving(t)
	e.kill(t)
	gone(t, fx.runs(t)[0])

	next := fx.start(t)
	next.publish("publish-next")
	if got := next.starts("start", "early"); got != "refused AUTHORITY_CHANGE_IN_PROGRESS" {
		t.Fatal("a start before the facts:", got)
	}
	if early := next.changed(next.ok("computer.authority.change", fx.takeAway(), "early-change")); early.Status != "refused" {
		t.Fatalf("a change before the facts: %s %s", early.Status, value(early.Code))
	}
	next.push(client, false)
	resumed := next.resumes("launch", false)
	if resumed.Status != "done" || value(resumed.Outcome) != "skipped" || len(fx.runs(t)) != 1 {
		t.Fatalf("the launch after a kill: %s %s", resumed.Status, value(resumed.Outcome))
	}
	if got := next.starts("start", "owner"); got != "done" {
		t.Fatal("the owner's start after a kill:", got)
	}
	next.end(t)
	gone(t, fx.runs(t)[1])
}

// The engine that takes the place of a killed one is told so, and gives the
// connection back, unless the owner had stopped it. A Stop the killed one never
// answered is made anew by the next one, which runs nothing: it leaves nothing to
// give back either, to this engine or to a later clean launch.
func TestTheSuccessorOfAKilledEngineGivesBackWhatWasNotStopped(t *testing.T) {
	t.Parallel()
	for name, by := range map[string]string{
		"running":                 "",
		"stopped by the owner":    "killed",
		"stopped by the next one": "next",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			stopped := by != ""
			fx := newFixture(t)
			client := fx.standIn(t)
			e := fx.start(t)
			e.approve(fx.workspace, "write")
			// Only a verified folder is given back without the owner.
			e.authority("verify-folder", wire.ComputerAuthorityChange{Command: `{"kind":"computer.verify-workspace","workspaceId":"` + fx.folder + `"}`,
				Verify: &wire.ComputerAuthorityVerify{WorkspaceId: fx.folder}})
			e.push(client, false)
			e.choose(client)
			e.connects("connect")
			stops := func(e *engine) {
				if got := e.stops("stop"); got != "done" {
					t.Fatal("the stop:", got)
				}
			}
			if by == "killed" {
				stops(e)
			}
			e.kill(t)
			gone(t, fx.runs(t)[0])

			next := fx.start(t)
			next.publish("publish-next")
			next.push(client, false)
			if by == "next" {
				stops(next)
			}
			want, runs := "started", 2
			if stopped {
				want, runs = "skipped", 1
			}
			successor := true
			got := next.launches("launch", wire.ComputerResumeLaunch{Successor: &successor})
			if got.Status != "done" || value(got.Outcome) != want || len(fx.runs(t)) != runs || next.connection().Running != !stopped {
				t.Fatalf("the launch: %s %s %s, %d runs", got.Status, value(got.Code), value(got.Outcome), len(fx.runs(t)))
			}
			next.end(t)
			gone(t, fx.runs(t)[runs-1])
			if !stopped {
				return
			}
			later := fx.start(t)
			later.publish("publish-later")
			later.push(client, false)
			if got := later.resumes("launch", true); got.Status != "done" || value(got.Outcome) != "skipped" || len(fx.runs(t)) != runs {
				t.Fatalf("a later clean launch: %s %s, %d runs", got.Status, value(got.Outcome), len(fx.runs(t)))
			}
			later.end(t)
		})
	}
}

// left takes the lock of the tunnel's folder, once it is free, as a client an
// earlier core left holds it.
func (fx *fixture) left(t *testing.T) *os.File {
	t.Helper()
	root := filepath.Join(fx.state, "secure-mcp-connector")
	must(t, os.MkdirAll(root, 0o700))
	held, err := os.OpenFile(filepath.Join(root, "client.lock"), os.O_RDWR|os.O_CREATE, 0o600)
	must(t, err)
	t.Cleanup(func() { _ = held.Close() })
	must(t, syscall.Flock(int(held.Fd()), syscall.LOCK_EX))
	return held
}

// stops is the owner's Stop, as it came out.
func (e *engine) stops(operation string) string {
	e.t.Helper()
	until := soon(30 * time.Second)
	halted := data[wire.ComputerConnectorStopped](e.t, "ComputerConnectorStopped",
		e.ok("computer.connector.stop", wire.ComputerConnectorStop{
			Kind:           "owner",
			DeadlineMillis: &until,
		}, operation))
	return strings.TrimSpace(halted.Status + " " + value(halted.Code))
}

// What the client runs from is read again after a start's wait for a client
// which was left: an app that has it elsewhere by then spawns nothing.
func TestAStartSpawnsNothingWhereTheResourcesMovedDuringItsWait(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	client := fx.standIn(t)
	e := fx.start(t)
	e.approve(fx.workspace, "read")
	e.push(client, false)
	e.choose(client)
	e.connects("connect")
	if got := e.stops("stop"); got != "done" {
		t.Fatal("the stop:", got)
	}
	held := fx.left(t)
	starting := e.start("computer.connector.start", wire.ComputerConnectorStart{Kind: "start"}, "start")
	// The resources were read and the client configured with them.
	fx.asks(t, "doctor", 2)
	e.pushes++
	e.ok("computer.desktop.facts", wire.ComputerDesktopFactsRequest{
		Counter: strconv.Itoa(e.pushes),
		Fresh:   e.fresh,
		Resources: &wire.ComputerDesktopResources{
			Executable: client.executable.Path,
			Directory:  fx.root,
			Home:       &client.host.Home,
			Temp:       &client.host.Temp,
			Client:     &client.executable,
		},
	}, "push-moved")
	must(t, held.Close())
	made := data[wire.ComputerConnectorStarted](t, "ComputerConnectorStarted", e.outcome(starting))
	if made.Status == "done" || value(made.Code) != "CONNECTOR_RUNTIME_UNREACHABLE" || len(fx.runs(t)) != 1 {
		t.Fatalf("the start: %s %s, %d runs", made.Status, value(made.Code), len(fx.runs(t)))
	}
}

// The owner's Stop wakes a start that waits for a client which was left, and is
// not confirmed until that client has let go.
func TestAStopOverAClientThatWasLeftIsUnknownUntilItEnds(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	client := fx.standIn(t)
	e := fx.start(t)
	e.approve(fx.workspace, "read")
	e.push(client, false)
	e.choose(client)
	e.connects("connect")
	if got := e.stops("stop"); got != "done" {
		t.Fatal("the stop:", got)
	}
	held := fx.left(t)
	starting := e.start("computer.connector.start", wire.ComputerConnectorStart{Kind: "start"}, "start")
	// The start waits for the lock once its doctor answered. Under the race
	// detector the stand-in ends a second after it answers.
	fx.asks(t, "doctor", 2)
	time.Sleep(3 * time.Second)
	if got := e.stops("stop-held"); got != "unknown CONNECTOR_EARLIER_CLIENT_ENDING" {
		t.Fatal("the stop beside the client:", got)
	}
	if made := data[wire.ComputerConnectorStarted](t, "ComputerConnectorStarted", e.outcome(starting)); made.Status == "done" {
		t.Fatal("the withdrawn start is told as done")
	}
	_, document := e.publish("publish-held")
	if strings.Contains(string(document), "outcome_unknown") || len(fx.runs(t)) != 1 {
		t.Fatalf("the start was not withdrawn: %d runs", len(fx.runs(t)))
	}
	must(t, held.Close())
	if got := e.stops("stop-after"); got != "done" {
		t.Fatal("the stop after the client ended:", got)
	}
	if got := e.starts("start", "again"); got != "done" {
		t.Fatal("a start after it:", got)
	}
	e.end(t)
}

// leftBehind is the next engine after a kill, beside a client that was left and
// holds the lock until the returned file is closed.
func leftBehind(t *testing.T) (*fixture, *engine, *os.File) {
	t.Helper()
	fx, e, client := serving(t)
	e.kill(t)
	gone(t, fx.runs(t)[0])
	held := fx.left(t)
	next := fx.start(t)
	next.publish("publish-next")
	next.push(client, false)
	return fx, next, held
}

// A Stop that only waits for a left client says so, and Farol asks by itself:
// once the client is gone it finishes the Stop, tells the window and starts
// nothing. The period is the product's own, half a minute.
func TestFarolFinishesAStopOnceALeftClientClosed(t *testing.T) {
	t.Parallel()
	fx, e, held := leftBehind(t)
	if got := e.stops("stop-held"); got != "unknown CONNECTOR_EARLIER_CLIENT_ENDING" {
		t.Fatal("the stop beside the client:", got)
	}
	if told := value(e.connection().EarlierClient); told != "closing" {
		t.Fatal("the window is told:", told)
	}
	must(t, held.Close())
	for end := time.Now().Add(90 * time.Second); value(e.connection().EarlierClient) != "closed"; time.Sleep(time.Second) {
		if time.Now().After(end) {
			t.Fatal("Farol did not finish the stop:", value(e.connection().EarlierClient))
		}
	}
	if len(fx.runs(t)) != 1 {
		t.Fatal("a client was started by itself:", fx.runs(t))
	}
	if got := e.starts("start", "again"); got != "done" {
		t.Fatal("a start after it:", got)
	}
	e.end(t)
}

// A launch that resumes beside a left client gets the same settling: Farol asks
// by itself, and the owner's start then works without a restart.
func TestALaunchResumeThatMetALeftClientIsSettled(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	client := fx.standIn(t)
	e := fx.start(t)
	e.approve(fx.workspace, "write")
	// Only a verified folder is given back without the owner.
	e.authority("verify-folder", wire.ComputerAuthorityChange{Command: `{"kind":"computer.verify-workspace","workspaceId":"` + fx.folder + `"}`,
		Verify: &wire.ComputerAuthorityVerify{WorkspaceId: fx.folder}})
	e.push(client, false)
	e.choose(client)
	e.connects("connect")
	e.kill(t)
	gone(t, fx.runs(t)[0])
	held := fx.left(t)
	next := fx.start(t)
	next.publish("publish-next")
	next.push(client, false)
	successor := true
	got := next.launches("launch", wire.ComputerResumeLaunch{Successor: &successor})
	if value(got.Outcome) != "unknown" || value(next.connection().EarlierClient) != "closing" {
		t.Fatalf("the launch beside the client: %s %s, told %q", got.Status, value(got.Outcome), value(next.connection().EarlierClient))
	}
	must(t, held.Close())
	for end := time.Now().Add(45 * time.Second); value(next.connection().EarlierClient) != "closed"; time.Sleep(time.Second) {
		if time.Now().After(end) {
			t.Fatal("Farol did not settle it:", value(next.connection().EarlierClient))
		}
	}
	if len(fx.runs(t)) != 1 {
		t.Fatal("a client was started by itself:", fx.runs(t))
	}
	if got := next.starts("start", "again"); got != "done" {
		t.Fatal("the owner's start after it:", got)
	}
	next.end(t)
}

// Quit beside a left client costs the one wait for its lock, five seconds, and
// the engine then ends.
func TestAQuitBesideALeftClientWaitsForItsLockOnce(t *testing.T) {
	t.Parallel()
	_, e, held := leftBehind(t)
	defer held.Close()
	until := soon(30 * time.Second)
	began := time.Now()
	halted := data[wire.ComputerConnectorStopped](t, "ComputerConnectorStopped",
		e.ok("computer.connector.stop", wire.ComputerConnectorStop{
			Kind:           "quit",
			DeadlineMillis: &until,
		}, "quit"))
	stopped := time.Since(began)
	began = time.Now()
	e.end(t)
	ended := time.Since(began)
	t.Logf("quit beside a left client: the stop %v, the engine's end %v", stopped, ended)
	if halted.Status != "unknown" || value(halted.Code) != "CONNECTOR_EARLIER_CLIENT_ENDING" || stopped > 9*time.Second || ended > 9*time.Second {
		t.Fatal(halted.Status, value(halted.Code), stopped, ended)
	}
}

// savedRuntime is the state of the connector the settings name, empty for none.
func (e *engine) savedRuntime(operation string) string {
	e.t.Helper()
	_, document := e.publish(operation)
	var recorded struct {
		Connectors struct {
			SecureMcp struct {
				Runtime *struct {
					State string
				}
			}
		}
	}
	must(e.t, json.Unmarshal(document, &recorded))
	if runtime := recorded.Connectors.SecureMcp.Runtime; runtime != nil {
		return runtime.State
	}
	return ""
}

// The next engine after a kill owns no tunnel and has tried no start. While a
// client that was left holds the lock its Stop is unknown, but the settings name
// no connector any more: a start waits for that client, and one that waited in
// vain is settled by the next Stop. No other engine is needed for either.
func TestTheNextEngineIsNotBoundByAClientThatWasLeft(t *testing.T) {
	t.Parallel()
	for name, waited := range map[string]bool{
		"it ends before the start": false,
		"it outlasts a start":      true,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fx, e, client := serving(t)
			e.kill(t)
			gone(t, fx.runs(t)[0])
			held := fx.left(t)
			next := fx.start(t)
			if state := next.savedRuntime("publish-next"); state != "ready" {
				t.Fatalf("the kill left the saved runtime %q", state)
			}
			next.push(client, false)
			if got := next.stops("stop-held"); got != "unknown CONNECTOR_EARLIER_CLIENT_ENDING" {
				t.Fatal("the stop beside the client:", got)
			}
			if state := next.savedRuntime("publish-held"); state != "" {
				t.Fatalf("after the stop the saved runtime is %q", state)
			}
			if waited {
				if got := next.starts("start", "start-held"); !strings.HasPrefix(got, "unknown ") || len(fx.runs(t)) != 1 {
					t.Fatal("the start beside the client:", got)
				}
			}
			must(t, held.Close())
			if waited {
				if got := next.stops("stop-after"); got != "done" {
					t.Fatal("the stop after the client ended:", got)
				}
			}
			if got := next.starts("start", "start-after"); got != "done" {
				t.Fatal("the start after the client ended:", got)
			}
			next.end(t)
		})
	}
}

// cutKeyChange leaves the settings as an engine does that ended between the two
// saves of a key change, and names the fence it raised.
func (fx *fixture) cutKeyChange(t *testing.T) *wire.ComputerCustodyRecovery {
	t.Helper()
	path := filepath.Join(fx.state, "config.json")
	raw, err := os.ReadFile(path)
	must(t, err)
	reader := json.NewDecoder(bytes.NewReader(raw))
	reader.UseNumber()
	var document map[string]any
	must(t, reader.Decode(&document))
	under := func(names ...string) map[string]any {
		at := document
		for _, name := range names {
			at = at[name].(map[string]any)
		}
		return at
	}
	next := func(object map[string]any, name string) string {
		count, err := object[name].(json.Number).Int64()
		must(t, err)
		object[name] = count + 1
		return strconv.FormatInt(count+1, 10)
	}
	connector := under("connectors", "secureMcp")
	connector["runtime"], connector["confirmed"] = nil, nil
	under("setup", "connect")["outcomeUnknown"] = true
	fence := &wire.ComputerCustodyRecovery{
		Generation: next(connector, "generation"),
		Revision:   next(document, "revision"),
	}
	raw, err = json.MarshalIndent(document, "", "  ")
	must(t, err)
	must(t, os.WriteFile(path, raw, 0o600))
	return fence
}

// An engine that ends inside a key change leaves the connection fenced. In the
// next one only a key that names the fence passes, and only once no client is
// left that may still use the old key.
func TestANewKeyReopensTheConnectionAfterALostKeyChange(t *testing.T) {
	t.Parallel()
	fx, e, client := serving(t)
	until := soon(30 * time.Second)
	if halted := data[wire.ComputerConnectorStopped](t, "ComputerConnectorStopped",
		e.ok("computer.connector.stop", wire.ComputerConnectorStop{
			Kind:           "owner",
			DeadlineMillis: &until,
		}, "stop")); halted.Status != "done" {
		t.Fatalf("the stop: %s %s", halted.Status, value(halted.Code))
	}
	e.kill(t)
	gone(t, fx.runs(t)[0])
	fence := fx.cutKeyChange(t)
	// The key of that change is still in the file it was written to first.
	lost := strings.Repeat("l", 32)
	must(t, os.WriteFile(filepath.Join(filepath.Dir(fx.state), "farol-private", "secure-mcp-connector",
		".control-plane-api-key.0f8fad5b-d9cb-469f-a165-70867728950e.tmp"), []byte(lost), 0o600))

	next := fx.start(t)
	next.publish("publish-next")
	next.push(client, false)
	entered := strings.Repeat("n", 32)
	enters := func(operation string, named *wire.ComputerCustodyRecovery) string {
		made := data[wire.ComputerConnectorConnected](t, "ComputerConnectorConnected", next.ok("computer.connector.connect",
			next.shownConnect(wire.ComputerConnectorConnect{
				TunnelId: saved.TunnelId,
				Key:      &entered,
				Recovery: named,
			}), operation))
		return strings.TrimSpace(made.Status + " " + made.Step + " " + value(made.Code))
	}
	if got := enters("unnamed", nil); got != "unknown credential-admission CONNECTOR_RUNTIME_OUTCOME_UNKNOWN" {
		t.Fatal("a key that names no fence:", got)
	}
	left := fx.left(t)
	if got := enters("beside", fence); got != "refused credentials CONNECTOR_ALREADY_RUNNING" {
		t.Fatal("a key beside a client that was left:", got)
	}
	must(t, left.Close())
	if got := enters("named", fence); got != "done complete" {
		t.Fatal("a key that names the fence:", got)
	}
	if len(fx.runs(t)) != 2 || !next.connection().Running {
		t.Fatalf("the client ran %d times", len(fx.runs(t)))
	}
	if got := enters("again", fence); got != "refused credential-admission CONNECTOR_RECOVERY_STALE" {
		t.Fatal("the same fence a second time:", got)
	}
	next.end(t)
	gone(t, fx.runs(t)[1])
	content(t, filepath.Join(filepath.Dir(fx.state), "farol-private", "secure-mcp-connector", "control-plane-api-key"), entered)
	fx.absent(t, entered)
	entries, err := os.ReadDir(filepath.Join(filepath.Dir(fx.state), "farol-private", "secure-mcp-connector"))
	must(t, err)
	if len(entries) != 1 {
		t.Fatal("a copy of the lost key was left", entries)
	}
}

// A client that was left goes on with the key it read: no new one is saved
// beside it, with no fence as with one.
func TestNoKeyIsSavedBesideAClientThatWasLeft(t *testing.T) {
	t.Parallel()
	fx, e, _ := serving(t)
	if got := e.stops("stop"); got != "done" {
		t.Fatal("the stop:", got)
	}
	held, entered := fx.left(t), strings.Repeat("n", 32)
	enters := func(operation string) string {
		made := data[wire.ComputerConnectorConnected](t, "ComputerConnectorConnected", e.ok("computer.connector.connect",
			e.shownConnect(wire.ComputerConnectorConnect{
				TunnelId: saved.TunnelId,
				Key:      &entered,
			}), operation))
		return strings.TrimSpace(made.Status + " " + made.Step + " " + value(made.Code))
	}
	file := filepath.Join(filepath.Dir(fx.state), "farol-private", "secure-mcp-connector", "control-plane-api-key")
	if got := enters("beside"); got != "refused credentials CONNECTOR_ALREADY_RUNNING" {
		t.Fatal("a key beside a client that was left:", got)
	}
	content(t, file, key)
	must(t, held.Close())
	if got := enters("after"); got != "done complete" {
		t.Fatal("a key after it ended:", got)
	}
	content(t, file, entered)
	e.end(t)
}

// resumes tells the launch as the desktop does, after a clean or an unclean run.
func (e *engine) resumes(operation string, clean bool) wire.ComputerResumeSignalled {
	e.t.Helper()
	return e.launches(operation, wire.ComputerResumeLaunch{PreviousRunClean: clean})
}

// launches is resumes with every fact of the launch that varies.
func (e *engine) launches(operation string, launch wire.ComputerResumeLaunch) wire.ComputerResumeSignalled {
	e.t.Helper()
	launch.Environment, launch.BuildEnvironment, launch.MayStart = "installed", "installed", true
	return data[wire.ComputerResumeSignalled](e.t, "ComputerResumeSignalled", e.ok("computer.resume.signal",
		wire.ComputerResumeSignal{
			Kind:   "launch",
			Launch: &launch,
		}, operation))
}

// Quit pushes that it began, stops the connector and retires the engine. The
// next launch gives the connection back once, and only that.
func TestAConnectionThatRanAtQuitComesBackOnce(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	client := fx.standIn(t)
	e := fx.start(t)
	e.push(client, false)
	e.choose(client)
	e.publish("publish")
	e.connects("connect")
	e.push(client, true)
	if got := e.starts("start", "late"); got != "refused AUTHORITY_CHANGE_IN_PROGRESS" {
		t.Fatal("a start after Quit began:", got)
	}
	if late := e.changed(e.ok("computer.authority.change", (&fixture{folder: "workspace"}).takeAway(), "late-change")); late.Status != "refused" ||
		value(late.Code) != "AUTHORITY_CHANGE_IN_PROGRESS" || late.Stopped || !e.connection().Running {
		t.Fatalf("a change after Quit began: %s %s", late.Status, value(late.Code))
	}
	if late := data[wire.ComputerCustodyAnswer](t, "ComputerCustodyAnswer", e.ok("computer.custody.configure",
		wire.ComputerCustodyConfigure{TunnelId: saved.TunnelId}, "late-key")); late.Status != "refused" ||
		value(late.Code) != "AUTHORITY_CHANGE_IN_PROGRESS" {
		t.Fatalf("a key change after Quit began: %s %s", late.Status, value(late.Code))
	}
	until := deadline()
	stopped := data[wire.ComputerConnectorStopped](t, "ComputerConnectorStopped",
		e.ok("computer.connector.stop", wire.ComputerConnectorStop{
			Kind:           "quit",
			DeadlineMillis: &until,
		}, "quit"))
	if stopped.Status != "done" {
		t.Fatalf("Quit's stop: %s %s", stopped.Status, value(stopped.Code))
	}
	gone(t, fx.runs(t)[0])
	e.session("quit")
	e.stop(t)

	next := fx.start(t)
	next.publish("publish-next")
	next.push(client, false)
	if first := next.resumes("launch", true); first.Status != "done" || value(first.Outcome) != "started" {
		t.Fatalf("the launch: %s %s %s", first.Status, value(first.Code), value(first.Outcome))
	}
	next.resumes("launch-again", true)
	if ran := fx.runs(t); len(ran) != 2 || !next.connection().Running {
		t.Fatalf("the client ran %d times", len(ran))
	}
	next.end(t)
	gone(t, fx.runs(t)[1])
}

// heldLock is the client's lock in the hands of a child the client left behind.
type heldLock struct {
	t    *testing.T
	home string
}

// Close ends the child and returns once the lock is free.
func (l heldLock) Close() error {
	l.t.Helper()
	if err := os.Remove(filepath.Join(l.home, childName)); err != nil {
		return err
	}
	l.stands(false)
	return nil
}

func (l heldLock) stands(wanted bool) {
	l.t.Helper()
	for end := time.Now().Add(answerBound); ; time.Sleep(5 * time.Millisecond) {
		if _, err := os.Lstat(filepath.Join(l.home, childReady)); (err == nil) == wanted {
			return
		}
		if time.Now().After(end) {
			l.t.Fatal("the client's child holds the lock:", !wanted)
		}
	}
}

// outlives lets the running client leave a child outside its group, which keeps
// the client's lock from before the client ends until it is closed.
func (fx *fixture) outlives(t *testing.T) heldLock {
	t.Helper()
	held := heldLock{t, fx.home}
	must(t, os.WriteFile(filepath.Join(fx.home, childName), nil, 0600))
	t.Cleanup(func() { _ = os.Remove(filepath.Join(fx.home, childName)) })
	held.stands(true)
	return held
}

// A recovery that meets a client which was left is settled like a start: Farol
// asks by itself, and the owner's start then works.
func TestARecoveryThatMetALeftClientIsSettled(t *testing.T) {
	t.Parallel()
	fx, e, _ := serving(t)
	health, _ := e.reads(e.session(""))
	pid, err := strconv.Atoi(strings.TrimPrefix(health.ExpectedInstanceId, standInPrefix))
	must(t, err)
	held := fx.outlives(t)
	must(t, syscall.Kill(pid, syscall.SIGKILL))
	for end, number := time.Now().Add(answerBound), 0; value(e.connection().EarlierClient) != "closing"; number++ {
		e.ok("computer.connector.signal", wire.ComputerConnectorSignal{Kind: "sample"}, "sample-"+strconv.Itoa(number))
		if time.Now().After(end) {
			t.Fatalf("the recovery: %+v", e.connection())
		}
		time.Sleep(200 * time.Millisecond)
	}
	must(t, held.Close())
	for end := time.Now().Add(45 * time.Second); value(e.connection().EarlierClient) != "closed"; time.Sleep(time.Second) {
		if time.Now().After(end) {
			t.Fatal("Farol did not settle it:", value(e.connection().EarlierClient))
		}
	}
	if _, document := e.publish("publish-settled"); strings.Contains(string(document), "outcome_unknown") || len(fx.runs(t)) != 1 {
		t.Fatalf("after the settling: %d runs", len(fx.runs(t)))
	}
	if got := e.starts("start", "again"); got != "done" {
		t.Fatal("the owner's start after it:", got)
	}
	e.end(t)
}

// An owner's Stop that a left client held is never given back, also after the
// app ended cleanly since. The runtime is saved as unknown at once. Quit records
// the Stop where the client is gone by then; where it is not, the next start
// finds the unknown.
func TestAnOwnersStopOverALeftClientIsNotResumed(t *testing.T) {
	t.Parallel()
	for name, released := range map[string]bool{
		"closed by Quit": true,
		"open at Quit":   false,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fx := newFixture(t)
			client := fx.standIn(t)
			e := fx.start(t)
			e.approve(fx.workspace, "write")
			// Only a verified folder is given back without the owner.
			e.authority("verify-folder", wire.ComputerAuthorityChange{Command: `{"kind":"computer.verify-workspace","workspaceId":"` + fx.folder + `"}`,
				Verify: &wire.ComputerAuthorityVerify{WorkspaceId: fx.folder}})
			e.push(client, false)
			e.choose(client)
			e.connects("connect")
			held := fx.outlives(t)
			if got := e.stops("stop-held"); got != "unknown CONNECTOR_EARLIER_CLIENT_ENDING" {
				t.Fatal("the stop beside the client:", got)
			}
			if _, document := e.publish("publish-held"); !strings.Contains(string(document), "outcome_unknown") {
				t.Fatal("the held stop left the runtime as it was")
			}
			if released {
				must(t, held.Close())
			}
			until := soon(30 * time.Second)
			quit := data[wire.ComputerConnectorStopped](t, "ComputerConnectorStopped",
				e.ok("computer.connector.stop", wire.ComputerConnectorStop{
					Kind:           "quit",
					DeadlineMillis: &until,
				}, "quit"))
			if (quit.Status == "done") != released {
				t.Fatalf("the quit: %s %s", quit.Status, value(quit.Code))
			}
			e.end(t)

			next := fx.start(t)
			next.publish("publish-next")
			next.push(client, false)
			if got := next.resumes("launch", true); value(got.Outcome) != "skipped" || len(fx.runs(t)) != 1 {
				t.Fatalf("the launch after it: %s %s, %d runs", got.Status, value(got.Outcome), len(fx.runs(t)))
			}
			if !released {
				must(t, held.Close())
				if got := next.stops("stop-after"); got != "done" {
					t.Fatal("the stop after the client ended:", got)
				}
			}
			if got := next.starts("start", "again"); got != "done" {
				t.Fatal("the owner's start:", got)
			}
			next.end(t)
		})
	}
}

// lose kills the running stand-in and asks the supervision to look until it has
// told of what it did about it.
func (e *engine) lose(sequence int) string {
	e.t.Helper()
	health, _ := e.reads(e.session(""))
	pid, err := strconv.Atoi(strings.TrimPrefix(health.ExpectedInstanceId, standInPrefix))
	must(e.t, err)
	must(e.t, syscall.Kill(pid, syscall.SIGKILL))
	return e.recoveryCode(sequence)
}

// recoveryCode is the code of the recovery number sequence, once there is one.
func (e *engine) recoveryCode(sequence int) string {
	e.t.Helper()
	for end, number := time.Now().Add(answerBound), 0; ; number++ {
		for _, report := range e.connection().Reports {
			if report.Sequence == strconv.Itoa(sequence) {
				return report.Code
			}
		}
		e.ok("computer.connector.signal", wire.ComputerConnectorSignal{Kind: "sample"},
			"look-"+strconv.Itoa(sequence)+"-"+strconv.Itoa(number))
		if time.Now().After(end) {
			e.t.Fatalf("no recovery %d: %+v", sequence, e.connection())
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// A client that keeps ending is started again three times and then no more: the
// connection stays stopped, and the owner's start is what tries again.
func TestAClientThatKeepsEndingIsNotStartedWithoutEnd(t *testing.T) {
	t.Parallel()
	fx, e, _ := serving(t)
	for number := 1; number <= 3; number++ {
		if code := e.lose(number); code != "recovered_attachment_check_needed" {
			t.Fatal("recovery", number, code)
		}
	}
	if code := e.lose(4); code != "CONNECTOR_RECOVERY_UNAVAILABLE" || len(fx.runs(t)) != 4 {
		t.Fatalf("the fourth loss: %s, %d runs", code, len(fx.runs(t)))
	}
	if seen := e.connection(); seen.Running || !seen.KeepsStopping {
		t.Fatalf("after the last loss: %+v", seen)
	}
	if got := e.starts("start", "again"); got != "done" || len(fx.runs(t)) != 5 {
		t.Fatal("the owner's start after it:", got)
	}
	if e.connection().KeepsStopping {
		t.Fatal("still said over the owner's start")
	}
	e.end(t)
}

// The limit is one, whichever engine starts the client: the engine that takes the
// place of a killed one counts on, also the start by which it gives the
// connection back.
func TestTheNextEngineCountsTheRestartsOn(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	client := fx.standIn(t)
	e := fx.start(t)
	e.approve(fx.workspace, "write")
	// Only a verified folder is given back without the owner.
	e.authority("verify-folder", wire.ComputerAuthorityChange{Command: `{"kind":"computer.verify-workspace","workspaceId":"` + fx.folder + `"}`,
		Verify: &wire.ComputerAuthorityVerify{WorkspaceId: fx.folder}})
	e.push(client, false)
	e.choose(client)
	e.connects("connect")
	for number := 1; number <= 2; number++ {
		if code := e.lose(number); code != "recovered_attachment_check_needed" {
			t.Fatal("recovery", number, code)
		}
	}
	successor := true
	for kill, want := range []string{"started", "start-refused"} {
		taken := e.connection().Restarts
		if len(taken) != kill+2 {
			t.Fatalf("told before kill %d: %+v", kill, taken)
		}
		e.kill(t)
		runs := fx.runs(t)
		gone(t, runs[len(runs)-1])
		e = fx.start(t)
		e.publish("publish-" + strconv.Itoa(kill))
		e.push(client, false)
		got := e.launches("launch", wire.ComputerResumeLaunch{
			Successor: &successor,
			Restarts:  &taken,
		})
		if seen := e.connection(); value(got.Outcome) != want || seen.Running != (kill == 0) || seen.KeepsStopping != (kill == 1) {
			t.Fatalf("the launch after kill %d: %s %s, %+v", kill, got.Status, value(got.Outcome), seen)
		}
	}
	if len(fx.runs(t)) != 4 {
		t.Fatal("runs:", fx.runs(t))
	}
	if got := e.starts("start", "again"); got != "done" {
		t.Fatal("the owner's start:", got)
	}
	e.end(t)
}

// The preview of a picked file publishes the approval again, and a connector
// serves only the publication its session was opened with. From the start on that
// is refused with nothing withdrawn, so the connector that comes up serves.
func TestAPreviewPublishesNothingUnderAConnector(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	fx.write(t, "workspace/status.txt", before)
	client := fx.standIn(t)
	e := fx.start(t)
	approved := e.approve(fx.workspace, "read")
	e.push(client, false)
	e.choose(client)
	refused := func(operation string) {
		t.Helper()
		answer := data[wire.SettingsDocumentAnswer](t, "SettingsDocumentAnswer",
			e.call("computer.settings.document.publish", wire.Empty{}, operation))
		if answer.Status != "refused" || value(answer.Code) != "CONNECTOR_STOP_REQUIRED" ||
			answer.State.Publication == nil || *answer.State.Publication != approved {
			t.Fatalf("%s: %s %s, serves %+v", operation, answer.Status, value(answer.Code), answer.State.Publication)
		}
	}
	held := fx.write(t, filepath.Join("home", commandName), "init")
	connecting := e.start("computer.connector.connect", e.shownConnect(saved), "connect")
	fx.asks(t, "init", 1)
	refused("publish-starting")
	must(t, os.Remove(held))
	if made := data[wire.ComputerConnectorConnected](t, "ComputerConnectorConnected", e.outcome(connecting)); made.Status != "done" {
		t.Fatalf("connect: %s at %s: %s", made.Status, made.Step, value(made.Code))
	}
	refused("publish-running")
	c := e.joins()
	c.discover()
	if got := c.read("status.txt"); got.Text != before {
		t.Fatalf("read: %q", got.Text)
	}
	c.ok("computer.member.leave", wire.ComputerMemberLeave{}, "")
	if got := e.stops("stop"); got != "done" {
		t.Fatal("the stop:", got)
	}
	if state, _ := e.publish("publish-stopped"); state.Publication == nil || *state.Publication == approved {
		t.Fatalf("a preview over a stopped connector: %+v", state)
	}
	e.end(t)
}

// Connect reports an unknown start until the running client is checked. A
// subsequent Start can refuse the same failure once its client is known gone.
func TestAConnectionOfAFailedClientIsRefused(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile(filepath.Join("..", "fixtures", "connect-failed-client.json"))
	must(t, err)
	var answers map[string]struct {
		Status        string
		ConnectStatus string
		Step          string
		Code          string
	}
	must(t, json.Unmarshal(raw, &answers))
	for command, want := range answers {
		t.Run(command, func(t *testing.T) {
			t.Parallel()
			fx := newFixture(t)
			client := fx.standIn(t)
			e := fx.start(t)
			e.approve(fx.workspace, "read")
			e.push(client, false)
			e.choose(client)
			fail := fx.write(t, filepath.Join("home", failName), command)
			made := data[wire.ComputerConnectorConnected](t, "ComputerConnectorConnected",
				e.ok("computer.connector.connect", e.shownConnect(saved), "connect"))
			if made.Status != want.ConnectStatus || made.Step != want.Step || value(made.Code) != want.Code {
				t.Fatalf("connect: %s at %s: %s", made.Status, made.Step, value(made.Code))
			}
			if got := e.starts("start", "again"); got != want.Status+" "+want.Code {
				t.Fatal("the start after it:", got)
			}
			must(t, os.Remove(fail))
			if got := e.starts("start", "after"); got != "done" {
				t.Fatal("the start once the client works:", got)
			}
			e.end(t)
		})
	}
}

func TestConnectObservesABlockedRepairAndTheFollowingStop(t *testing.T) {
	fx, e, client := serving(t)
	e.kill(t)
	gone(t, fx.runs(t)[0])
	held := fx.left(t)
	next := fx.start(t)
	next.publish("publish-next")
	next.push(client, false)
	next.resumes("launch", false)

	input := next.shownConnect(wire.ComputerConnectorConnect{TunnelId: saved.TunnelId})
	pending := next.start("computer.connector.connect", input, "repair")
	seen := next.connection()
	for value(seen.Step) != "repair" && seen.Outcome == nil {
		if seen.Sequence == "" {
			t.Fatal("no sequence")
		}
		seen = data[wire.ComputerConnectorObserved](t, "ComputerConnectorObserved", next.ok("computer.connector.observe", wire.ComputerConnectorObserve{
			After:          seen.Sequence,
			DeadlineMillis: deadline(),
		}, ""))
	}
	if value(seen.Step) != "repair" || seen.Outcome != nil {
		t.Fatal(seen)
	}
	made := data[wire.ComputerConnectorConnected](t, "ComputerConnectorConnected", next.outcome(pending))
	if made.Status != "unknown" || made.Step != "repair" {
		t.Fatal(made.Status, made.Step, value(made.Code))
	}
	if after := next.connection(); value(after.Step) != "repair" || value(after.Outcome) != "unknown" {
		t.Fatal(after)
	}
	must(t, held.Close())
	if next.stops("disconnect") != "done" || value(next.connection().OwnerStops) != "1" {
		t.Fatal("the Stop was not observed")
	}
	next.end(t)
}
