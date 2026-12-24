package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// flowStarts is a start of the folder flow, which no owner pressed.
func (e *engine) flowStarts(operation string) string {
	e.t.Helper()
	made := data[wire.ComputerConnectorStarted](e.t, "ComputerConnectorStarted",
		e.ok("computer.connector.start", wire.ComputerConnectorStart{Kind: "start", Resume: new(true)}, operation))
	return strings.TrimSpace(made.Status + " " + value(made.Code))
}

// flowStops is the Stop of the folder flow.
func (e *engine) flowStops(operation string) string {
	e.t.Helper()
	made := data[wire.ComputerConnectorStopped](e.t, "ComputerConnectorStopped",
		e.ok("computer.connector.stop", wire.ComputerConnectorStop{Kind: "owner", Resume: new(true)}, operation))
	return strings.TrimSpace(made.Status + " " + value(made.Code))
}

func (e *engine) verifies(operation string) {
	e.t.Helper()
	e.authority(operation, wire.ComputerAuthorityChange{Command: `{"kind":"computer.verify-workspace","workspaceId":"` + e.fx.folder + `"}`,
		Verify: &wire.ComputerAuthorityVerify{WorkspaceId: e.fx.folder}})
}

// folderChanges are the three changes as the folder flow asks for them. An add
// and a removal end the connector themselves, over an update the flow stops it.
var folderChanges = map[string]func(t *testing.T, e *engine, second string){
	"add": func(t *testing.T, e *engine, _ string) { e.authority("change", e.fx.adds(t, "third")) },
	"update": func(t *testing.T, e *engine, _ string) {
		if got := e.flowStops("flow-stop"); got != "done" {
			t.Fatal("the flow's stop:", got)
		}
		e.authority("change", e.fx.access("read"))
	},
	"remove": func(_ *testing.T, e *engine, second string) {
		// The first folder is the one the flow checks again.
		kept := e.fx.folder
		e.fx.folder = second
		change := e.fx.takeAway()
		e.fx.folder = kept
		e.authority("change", change)
	},
}

// twoFolders is an engine that runs the connector over two folders, and the ID
// of the second.
func twoFolders(t *testing.T) (*fixture, *engine, string) {
	t.Helper()
	fx := newFixture(t)
	client := fx.standIn(t)
	e := fx.start(t)
	e.approve(fx.workspace, "write")
	second := value(e.authority("second", fx.adds(t, "second")).WorkspaceId)
	e.verifies("verify-folder")
	e.push(client, false)
	e.choose(client)
	e.connects("connect")
	return fx, e, second
}

const byOwner = "refused CONNECTOR_STOPPED_BY_OWNER"

// A folder change gives back the connection it ended, once, and never one that
// the owner disconnected, whenever he did and whatever the settings took of it.
func TestAFolderChangeGivesBackOnlyWhatItEnded(t *testing.T) {
	t.Parallel()
	saves := func(t *testing.T, e *engine) {
		if got := e.stops("disconnect"); got != "done" {
			t.Fatal("the Disconnect:", got)
		}
	}
	for change, made := range folderChanges {
		for name, row := range map[string]struct {
			before, during func(*testing.T, *engine)
			want           string
			ran            int
		}{
			"no Disconnect":                 {nil, nil, "done", 2},
			"disconnected before":           {saves, nil, byOwner, 1},
			"disconnected before, unsaved":  {func(t *testing.T, e *engine) { e.stopsUnsaved(t, "disconnect") }, nil, byOwner, 1},
			"disconnected during the check": {nil, saves, byOwner, 1},
		} {
			t.Run(change+"/"+name, func(t *testing.T) {
				t.Parallel()
				fx, e, second := twoFolders(t)
				if row.before != nil {
					row.before(t, e)
				}
				made(t, e, second)
				if row.during != nil {
					row.during(t, e)
				}
				e.verifies("verify-again")
				if got := e.flowStarts("flow-start"); got != row.want || len(fx.runs(t)) != row.ran {
					t.Fatalf("the flow's start: %s, %d clients ran", got, len(fx.runs(t)))
				}
				if row.want == "done" {
					// One change gives back once: the next start is not its own.
					if got := e.stops("stop"); got != "done" {
						t.Fatal("stop:", got)
					}
				}
				if got := e.flowStarts("flow-start-again"); got != byOwner || len(fx.runs(t)) != row.ran {
					t.Fatalf("a second start: %s, %d clients ran", got, len(fx.runs(t)))
				}
				if got := e.starts("start", "start"); got != "done" || len(fx.runs(t)) != row.ran+1 {
					t.Fatalf("the owner's Connect: %s, %d clients ran", got, len(fx.runs(t)))
				}
				e.end(t)
			})
		}
	}
}

// The flow's start leaves the hold of a Disconnect that was not saved.
func TestTheFolderFlowDoesNotEndTheHold(t *testing.T) {
	t.Parallel()
	fx, e, _ := resumable(t)
	drained := e.drains("update")
	e.stopsUnsaved(t, "disconnect")
	if got := e.flowStarts("flow-start"); got != byOwner {
		t.Error("the flow's start:", got)
	}
	if off := e.callsOff("called-off", drained); off != "start-refused" || len(fx.runs(t)) != 1 {
		t.Fatalf("the hold ended: %s, %d clients ran", off, len(fx.runs(t)))
	}
	e.end(t)
}

// A Disconnect ends the start that the flow has under way.
func TestADisconnectWinsOverTheFolderFlowsStart(t *testing.T) {
	t.Parallel()
	fx, e, _ := resumable(t)
	if got := e.flowStops("flow-stop"); got != "done" {
		t.Fatal("the flow's stop:", got)
	}
	hold := fx.write(t, filepath.Join("home", holdName), "")
	asked := e.start("computer.connector.start", wire.ComputerConnectorStart{Kind: "start", Resume: new(true)}, "flow-start")
	second := fx.begun(t, 2)
	if got := e.stops("disconnect"); got != "done" {
		t.Fatal("the Disconnect:", got)
	}
	gone(t, second)
	must(t, os.Remove(hold))
	if made := data[wire.ComputerConnectorStarted](t, "ComputerConnectorStarted", e.outcome(asked)); made.Status == "done" {
		t.Fatal("the withdrawn start is told as done")
	}
	if got := e.flowStarts("flow-start-again"); got != byOwner || e.connection().Running || len(fx.runs(t)) != 2 {
		t.Fatal("the flow starts after the Disconnect:", got)
	}
	if got := e.starts("start", "start"); got != "done" || len(fx.runs(t)) != 3 {
		t.Fatal("the owner's Connect:", got)
	}
	e.end(t)
}

// The next engine ended no connector, so it knows of none to give back, and of
// no Disconnect either.
func TestTheNextEngineGivesNothingBackToAFolderFlow(t *testing.T) {
	t.Parallel()
	fx, e, client := resumable(t)
	if got := e.flowStops("flow-stop"); got != "done" {
		t.Fatal("the flow's stop:", got)
	}
	e.kill(t)
	next := fx.next(t, client)
	if got := next.flowStarts("flow-start"); got != "refused CONNECTOR_START_FAILED" || len(fx.runs(t)) != 1 {
		t.Fatalf("the flow's start: %s, %d clients ran", got, len(fx.runs(t)))
	}
	if got := next.starts("start", "start"); got != "done" || len(fx.runs(t)) != 2 {
		t.Fatal("the owner's Connect:", got)
	}
	next.end(t)
}
