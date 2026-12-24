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

// drains is an update's Stop of the connector and names what it drained.
func (e *engine) drains(operation string) string {
	e.t.Helper()
	drained := data[wire.ComputerConnectorStopped](e.t, "ComputerConnectorStopped",
		e.ok("computer.connector.stop", wire.ComputerConnectorStop{Kind: "update"}, operation))
	if drained.Status != "done" || drained.Drain == nil {
		e.t.Fatalf("the update's stop: %s %s", drained.Status, value(drained.Code))
	}
	return *drained.Drain
}

// callsOff calls that update off and says what became of the connection.
func (e *engine) callsOff(operation, drained string) string {
	e.t.Helper()
	return value(data[wire.ComputerResumeSignalled](e.t, "ComputerResumeSignalled", e.ok("computer.resume.signal",
		wire.ComputerResumeSignal{Kind: "calledoff", Drain: &drained}, operation)).Outcome)
}

// unfenced says that nobody holds the fence, without which nothing starts.
func (e *engine) unfenced(client tunnel) {
	e.t.Helper()
	e.pushes++
	held, count := false, strconv.Itoa(e.pushes)
	e.ok("computer.desktop.facts", wire.ComputerDesktopFactsRequest{Counter: count,
		Fence: &wire.ComputerDesktopFence{Status: "kept", Held: &held},
		Resources: &wire.ComputerDesktopResources{Executable: client.executable.Path, Directory: filepath.Join(e.fx.root, "tmp"),
			Home: &client.host.Home, Temp: &client.host.Temp, Client: &client.executable}}, "push-"+count)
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

// agent says whether an Agent works, which keeps Farol from checking a folder.
func (e *engine) agent(client tunnel, works bool) {
	e.t.Helper()
	e.pushes++
	held, count := true, strconv.Itoa(e.pushes)
	e.ok("computer.desktop.facts", wire.ComputerDesktopFactsRequest{Counter: count, Agent: works,
		Fence: &wire.ComputerDesktopFence{Status: "kept", Held: &held},
		Resources: &wire.ComputerDesktopResources{Executable: client.executable.Path, Directory: filepath.Join(e.fx.root, "tmp"),
			Home: &client.host.Home, Temp: &client.host.Temp, Client: &client.executable}}, "push-"+count)
}

// The update was drained before the owner's Disconnect, whose record failed: the
// settings still say that the connection is owed back.
func TestAnUpdateCalledOffKeepsToADisconnectThatWasNotSaved(t *testing.T) {
	t.Parallel()
	fx, e, _ := resumable(t)
	drained := e.drains("update")
	e.stopsUnsaved(t, "disconnect")
	off := e.callsOff("called-off", drained)
	if ran := len(fx.runs(t)); off != "start-refused" || ran != 1 || e.connection().Running {
		t.Fatalf("Farol connected after the Disconnect: %s, %d clients ran", off, ran)
	}
	if got := e.starts("start", "start"); got != "done" || len(fx.runs(t)) != 2 {
		t.Fatal("the owner's own start:", got)
	}
	e.end(t)
}

// A Connect that is refused before it sends anything is no Connect: the hold of
// the Disconnect stays.
func TestARefusedConnectLeavesTheHold(t *testing.T) {
	t.Parallel()
	fx, e, client := resumable(t)
	drained := e.drains("update")
	e.stopsUnsaved(t, "disconnect")
	e.unfenced(client)
	if got := e.starts("start", "refused"); !strings.HasPrefix(got, "refused ") {
		t.Fatal("a start without the fence:", got)
	}
	e.push(client, false)
	if got := e.callsOff("called-off", drained); got != "start-refused" || len(fx.runs(t)) != 1 {
		t.Fatalf("Farol connected under the hold: %s, %d clients ran", got, len(fx.runs(t)))
	}
	e.end(t)
}

// The owner's Connect ends the hold: an update after it is given back.
func TestADoneConnectEndsTheHold(t *testing.T) {
	t.Parallel()
	fx, e, _ := resumable(t)
	e.stopsUnsaved(t, "disconnect")
	if got := e.starts("start", "start"); got != "done" || len(fx.runs(t)) != 2 {
		t.Fatal("the owner's own start:", got)
	}
	if got := e.callsOff("called-off", e.drains("update")); got != "started" || len(fx.runs(t)) != 3 {
		t.Fatalf("what the update ended was not given back: %s, %d clients ran", got, len(fx.runs(t)))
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
	next.agent(client, true)
	if got := next.resumes("launch", true); value(got.Outcome) != "waiting" {
		t.Fatalf("the launch beside an Agent: %s %s", got.Status, value(got.Outcome))
	}
	next.stopsUnsaved(t, "disconnect")
	next.agent(client, false)
	next.ok("computer.resume.signal", wire.ComputerResumeSignal{Kind: "answered"}, "answered")
	for end := time.Now().Add(answerBound); next.connection().Folder != nil; time.Sleep(5 * time.Millisecond) {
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
