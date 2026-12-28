//go:build darwin || linux

package engine

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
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

// editing tells the desktop's part and enters an edit, which keeps Farol from
// checking a folder until the answered function leaves it.
func (e *engine) editing(client tunnel) (leave func()) {
	e.t.Helper()
	e.recovers()
	e.pushes++
	count := strconv.Itoa(e.pushes)
	e.ok("computer.desktop.facts", wire.ComputerDesktopFactsRequest{Counter: count,
		Resources: &wire.ComputerDesktopResources{Executable: client.executable.Path, Directory: filepath.Join(e.fx.root, "tmp"),
			Home: &client.host.Home, Temp: &client.host.Temp, Client: &client.executable}}, "push-"+count)
	entered := data[wire.ComputerDesktopEnterResponse](e.t, "ComputerDesktopEnterResponse",
		e.ok("computer.desktop.enter", wire.ComputerDesktopEnterRequest{Kind: "workspace-mutation", OperationId: "edit"}, "enter-edit"))
	if entered.Admission != "entered" {
		e.t.Fatal("the edit:", entered.Admission)
	}
	return func() {
		e.t.Helper()
		e.ok("computer.desktop.leave", wire.ComputerDesktopLeaveRequest{OperationId: "edit"}, "leave-edit")
	}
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
	fx, e, _ := resumable(t)
	drained := e.drains("update")
	e.stopsUnsaved(t, "disconnect")
	held := data[wire.ComputerAuthorityHeld](t, "ComputerAuthorityHeld",
		e.ok("computer.authority.hold", wire.ComputerAuthorityHold{Kind: "update"}, "hold"))
	if held.Status != "done" {
		t.Fatalf("the hold: %s %s", held.Status, value(held.Code))
	}
	if got := e.starts("start", "refused"); got != "refused AUTHORITY_CHANGE_IN_PROGRESS" {
		t.Fatal("a start beside an update:", got)
	}
	e.ok("computer.authority.release", wire.ComputerAuthorityRelease{Id: *held.Id}, "release")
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
	leave := next.editing(client)
	if got := next.resumes("launch", true); value(got.Outcome) != "waiting" {
		t.Fatalf("the launch beside an edit: %s %s", got.Status, value(got.Outcome))
	}
	next.stopsUnsaved(t, "disconnect")
	leave()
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
