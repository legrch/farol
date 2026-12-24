//go:build darwin || linux

package engine

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// linked compares what the core observes of the connector at one step with the
// case that the window's test reads for the same step, so that what the window
// says rests on what this engine really answers.
func (e *engine) linked(step string) {
	e.t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "fixtures", "connection-link-cases.json"))
	must(e.t, err)
	var cases []struct {
		Step     string
		Observed struct{ Running, Starting, Restoring bool }
	}
	must(e.t, json.Unmarshal(raw, &cases))
	for _, row := range cases {
		if row.Step != step {
			continue
		}
		seen := e.connection()
		got := struct{ Running, Starting, Restoring bool }{seen.Running, seen.Starting, seen.Restoring}
		if got != row.Observed {
			e.t.Fatalf("%s: observed %+v, the window is told %+v", step, got, row.Observed)
		}
		return
	}
	e.t.Fatal("no case for", step)
}

// next is the engine of the next start of the app, served up to its launch.
func (fx *fixture) next(t *testing.T, client tunnel) *engine {
	t.Helper()
	e := fx.start(t)
	e.publish("publish-next")
	e.push(client, false)
	return e
}

// What the window may say of the connection, step by step: the saved runtime
// stays ready through every one of them, and only one is a connection.
func TestOnlyAConnectorThatRunsIsObservedAsOne(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	client := fx.standIn(t)
	e := fx.start(t)
	e.push(client, false)
	e.choose(client)
	e.publish("publish")
	e.connects("connect")
	e.linked("resumed")
	e.quits(client)

	clean := wire.ComputerResumeLaunch{PreviousRunClean: true}
	held := fx.next(t, client)
	held.linked("restarted")
	// The launch's folder check ends before the update takes the authority.
	checked := data[wire.FolderWithdrawAnswer](t, "FolderWithdrawAnswer",
		held.ok("computer.folder.withdraw", wire.Empty{}, "check-held"))
	update := data[wire.ComputerAuthorityHeld](t, "ComputerAuthorityHeld",
		held.ok("computer.authority.hold", wire.ComputerAuthorityHold{Kind: "update"}, "hold"))
	if update.Status != "done" {
		t.Fatalf("the hold: %s %s", update.Status, value(update.Code))
	}
	launch := clean
	launch.Environment, launch.BuildEnvironment, launch.Settled = "installed", "installed", checked.Settled
	got := data[wire.ComputerResumeSignalled](t, "ComputerResumeSignalled", held.ok("computer.resume.signal",
		wire.ComputerResumeSignal{Kind: "launch", Launch: &launch}, "launch"))
	if value(got.Outcome) != "waiting" {
		t.Fatalf("a launch under a hold: %s %s", got.Status, value(got.Outcome))
	}
	held.linked("held")
	held.ok("computer.authority.release", wire.ComputerAuthorityRelease{Id: *update.Id}, "release")
	// An answered command has the owed start asked again without its delay.
	held.ok("computer.resume.signal", wire.ComputerResumeSignal{Kind: "answered"}, "answered")
	// The client runs before the start's own turn has ended.
	for deadline := time.Now().Add(answerBound); ; time.Sleep(50 * time.Millisecond) {
		if seen := held.connection(); seen.Running && !seen.Starting && !seen.Restoring {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the owed start was never made")
		}
	}
	held.linked("resumed")

	// A force quit is the end of the engine with nothing asked of it.
	held.kill(t)
	gone(t, fx.runs(t)[1])
	crashed := fx.next(t, client)
	if got := crashed.launches("launch", wire.ComputerResumeLaunch{}); value(got.Outcome) != "skipped" {
		t.Fatalf("the launch after a force quit: %s %s", got.Status, value(got.Outcome))
	}
	crashed.linked("force-quit")
	crashed.quitsFresh(client)

	must(t, filepath.WalkDir(fx.root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.Name() != "control-plane-api-key" {
			return err
		}
		return os.Remove(path)
	}))
	refused := fx.next(t, client)
	if got := refused.launches("launch", clean); value(got.Outcome) != "start-refused" {
		t.Fatalf("a launch without the key: %s %s", got.Status, value(got.Outcome))
	}
	refused.linked("refused")
	refused.end(t)
}
