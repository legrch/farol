//go:build darwin || linux

package engine

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// resumable is an engine that runs the connector over a verified folder: only
// such a one is given back without the owner.
func resumable(t *testing.T) (*fixture, *engine, tunnel) {
	t.Helper()
	fx := newFixture(t)
	client := fx.standIn(t)
	e := fx.start(t)
	e.approve(fx.workspace, "write")
	e.authority("verify-folder", wire.ComputerAuthorityChange{Command: `{"kind":"computer.verify-workspace","workspaceId":"` + fx.folder + `"}`,
		Verify: &wire.ComputerAuthorityVerify{WorkspaceId: fx.folder}})
	e.push(client, false)
	e.choose(client)
	e.connects("connect")
	return fx, e, client
}

// stopsUnsaved is the owner's Disconnect while no write of the settings lands.
func (e *engine) stopsUnsaved(t *testing.T, operation string) {
	t.Helper()
	must(t, os.Chmod(e.fx.state, 0o500))
	defer func() { must(t, os.Chmod(e.fx.state, 0o700)) }()
	if got := e.stops(operation); got != "unknown CONNECTOR_STOP_UNCONFIRMED" {
		t.Fatal("a Disconnect that could not be saved:", got)
	}
}

// unknownEdit leaves the settings as an edit does whose outcome was lost.
func (fx *fixture) unknownEdit(t *testing.T) {
	t.Helper()
	path := filepath.Join(fx.state, "config.json")
	raw, err := os.ReadFile(path)
	must(t, err)
	reader := json.NewDecoder(bytes.NewReader(raw))
	reader.UseNumber()
	var document map[string]any
	must(t, reader.Decode(&document))
	computer := document["setup"].(map[string]any)["computer"].(map[string]any)
	computer["outcomeUnknown"], computer["reachable"], computer["verified"] = true, "unknown", nil
	raw, err = json.MarshalIndent(document, "", "  ")
	must(t, err)
	must(t, os.WriteFile(path, raw, 0o600))
}

// holding tells the desktop's part and holds the authority, which keeps Farol
// from checking a folder until the answered function gives it back.
func (e *engine) holding(client tunnel) (release func()) {
	e.t.Helper()
	e.recovers()
	e.pushes++
	count := strconv.Itoa(e.pushes)
	e.ok("computer.desktop.facts", wire.ComputerDesktopFactsRequest{Counter: count,
		Resources: &wire.ComputerDesktopResources{
			Executable: client.executable.Path,
			Directory:  filepath.Join(e.fx.root, "tmp"),
			Home:       &client.host.Home,
			Temp:       &client.host.Temp,
			Client:     &client.executable,
		}}, "push-"+count)
	held := data[wire.ComputerAuthorityHeld](e.t, "ComputerAuthorityHeld",
		e.ok("computer.authority.hold", wire.ComputerAuthorityHold{Kind: "check"}, "hold"))
	if held.Status != "done" {
		e.t.Fatalf("the hold: %s %s", held.Status, value(held.Code))
	}
	return func() {
		e.t.Helper()
		e.ok("computer.authority.release", wire.ComputerAuthorityRelease{Id: *held.Id}, "release")
	}
}

// flowStarts is a start of the folder flow, which no owner pressed.
func (e *engine) flowStarts(operation string) string {
	e.t.Helper()
	made := data[wire.ComputerConnectorStarted](e.t, "ComputerConnectorStarted",
		e.ok("computer.connector.start", wire.ComputerConnectorStart{
			Kind:   "start",
			Resume: new(true),
		}, operation))
	return strings.TrimSpace(made.Status + " " + value(made.Code))
}

// flowStops is the Stop of the folder flow.
func (e *engine) flowStops(operation string) string {
	e.t.Helper()
	made := data[wire.ComputerConnectorStopped](e.t, "ComputerConnectorStopped",
		e.ok("computer.connector.stop", wire.ComputerConnectorStop{
			Kind:   "owner",
			Resume: new(true),
		}, operation))
	return strings.TrimSpace(made.Status + " " + value(made.Code))
}

// A Connect that is refused before it sends anything is no Connect: the hold of
// the Disconnect stays.
func TestARefusedConnectLeavesTheHold(t *testing.T) {
	t.Parallel()
	fx, e, _ := resumable(t)
	e.stopsUnsaved(t, "disconnect")
	held := data[wire.ComputerAuthorityHeld](t, "ComputerAuthorityHeld",
		e.ok("computer.authority.hold", wire.ComputerAuthorityHold{Kind: "check"}, "hold"))
	if held.Status != "done" {
		t.Fatalf("the hold: %s %s", held.Status, value(held.Code))
	}
	if got := e.starts("start", "refused"); got != "refused CONNECTOR_ALREADY_RUNNING" {
		t.Fatal("a start beside a check:", got)
	}
	e.ok("computer.authority.release", wire.ComputerAuthorityRelease{Id: *held.Id}, "release")
	got := e.flowStarts("automatic")
	if seen := e.connection(); got != "refused CONNECTOR_STOPPED_BY_OWNER" || len(fx.runs(t)) != 1 || seen.Running || seen.Starting {
		t.Fatalf("automatic start after a refused Connect: %s, %d clients ran", got, len(fx.runs(t)))
	}
	e.end(t)
}

// The owner's Connect ends the hold.
func TestADoneConnectEndsTheHold(t *testing.T) {
	t.Parallel()
	fx, e, _ := resumable(t)
	e.stopsUnsaved(t, "disconnect")
	if got := e.starts("start", "start"); got != "done" || len(fx.runs(t)) != 2 {
		t.Fatal("the owner's own start:", got)
	}
	// A folder check gives back the live connector it stopped.
	if got := e.flowStops("folder-stop"); got != "done" {
		t.Fatal(got)
	}
	e.authority("recheck", wire.ComputerAuthorityChange{Command: `{"kind":"computer.verify-workspace","workspaceId":"` + fx.folder + `"}`,
		Verify: &wire.ComputerAuthorityVerify{WorkspaceId: fx.folder}})
	if got := e.flowStarts("automatic"); got != "done" || len(fx.runs(t)) != 3 || !e.connection().Running {
		t.Fatalf("automatic start after Connect: %s, %d clients ran", got, len(fx.runs(t)))
	}
	e.end(t)
}

// Farol settles a lost edit after the Disconnect, and that alone.
func TestAFolderCheckKeepsToADisconnectThatWasNotSaved(t *testing.T) {
	t.Parallel()
	fx, e, client := resumable(t)
	e.quits(client)
	fx.unknownEdit(t)

	next := fx.start(t)
	next.publish("publish-next")
	release := next.holding(client)
	if got := next.resumes("launch", true); value(got.Outcome) != "waiting" {
		t.Fatalf("the launch beside a hold: %s %s", got.Status, value(got.Outcome))
	}
	next.stopsUnsaved(t, "disconnect")
	release()
	next.ok("computer.resume.signal", wire.ComputerResumeSignal{Kind: "answered"}, "answered")
	// A check that meets the late save of the Disconnect is refused, and Farol
	// makes it again after its delay of 30 seconds.
	for end := time.Now().Add(30*time.Second + answerBound); next.connection().Folder != nil; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the folder was not checked:", value(next.connection().Folder))
		}
	}
	// A start would follow the check at once.
	for end := time.Now().Add(2 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if seen := next.connection(); len(fx.runs(t)) != 1 || seen.Running || seen.Starting || seen.Restoring {
			t.Fatalf("Farol connects after the Disconnect: %+v", seen)
		}
	}
	if got := next.starts("start", "start"); got != "done" || len(fx.runs(t)) != 2 {
		t.Fatal("the owner's own start:", got)
	}
	next.end(t)
}
