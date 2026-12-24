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

// linked compares what the core saves and observes of the connector at one step
// with the case that the window's test reads for the same step, so that what the
// window says rests on what this engine really answers.
func (e *engine) linked(step string) {
	e.t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "fixtures", "connection-link-cases.json"))
	must(e.t, err)
	var cases []struct {
		Step     string
		Saved    *string
		Observed struct{ Running, Starting, Restoring bool }
	}
	must(e.t, json.Unmarshal(raw, &cases))
	for _, row := range cases {
		if row.Step != step {
			continue
		}
		seen := e.connection()
		// A client that began may be noted as this core's a moment later.
		if row.Observed.Running {
			until(e.t, "the client is this core's", func() bool { seen = e.connection(); return seen.Running })
		}
		got := struct{ Running, Starting, Restoring bool }{seen.Running, seen.Starting, seen.Restoring}
		// Read, never publish: a publication of its own would end the consent
		// that a recovery of the open session needs.
		state := data[wire.SettingsDocumentState](e.t, "SettingsDocumentState", e.ok("computer.settings.document.next",
			wire.SettingsDocumentNext{After: "0", DeadlineMillis: soon(time.Second)}, ""))
		if state.Document == nil {
			e.t.Fatalf("%s: no settings document: %+v", step, state)
		}
		document, err := base64.StdEncoding.DecodeString(*state.Document)
		must(e.t, err)
		var held struct {
			Connectors struct {
				SecureMcp struct {
					Runtime *struct{ State string }
				}
			}
		}
		must(e.t, json.Unmarshal(document, &held))
		saved := ""
		if runtime := held.Connectors.SecureMcp.Runtime; runtime != nil {
			saved = runtime.State
		}
		if got != row.Observed || saved != value(row.Saved) {
			e.t.Fatalf("%s: saved %q and observed %+v, the window is told %q and %+v", step, saved, got, value(row.Saved), row.Observed)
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

// askResume asks for the launch's resume after a clean run and does not wait for
// it.
func (e *engine) askResume() string {
	e.t.Helper()
	checked := data[wire.FolderWithdrawAnswer](e.t, "FolderWithdrawAnswer", e.ok("computer.folder.withdraw", wire.Empty{}, "check"))
	return e.start("computer.resume.signal", wire.ComputerResumeSignal{Kind: "launch", Launch: &wire.ComputerResumeLaunch{
		Environment: "installed", BuildEnvironment: "installed", PreviousRunClean: true, Settled: checked.Settled}}, "launch")
}

// runsOn waits until the connector runs and nothing is under way or owed.
func (e *engine) runsOn() {
	e.t.Helper()
	until(e.t, "the connector runs", func() bool {
		seen := e.connection()
		return seen.Running && !seen.Starting && !seen.Restoring
	})
}

// What the window may say of the connection, step by step: what is saved as
// ready is what Farol wants to restore, a start clears it before it starts, and
// only a runtime observed running is a connection. A refused resume is observed
// over a Stop nobody finished, in stuck_test.go.
func TestOnlyAConnectorThatRunsIsObservedAsOne(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	client := fx.standIn(t)
	e := fx.start(t)
	e.push(client, false)
	e.choose(client)
	e.publish("publish")
	// A file holds each client before it reports, so that the start is looked
	// at while it is under way.
	hold := func() (release func()) {
		held := fx.write(t, filepath.Join("home", holdName), "")
		return func() { must(t, os.Remove(held)) }
	}

	release := hold()
	connecting := e.start("computer.connector.connect", saved, "connect")
	fx.begun(t, 1)
	e.linked("first-connect")
	release()
	if made := data[wire.ComputerConnectorConnected](t, "ComputerConnectorConnected", e.outcome(connecting)); made.Status != "done" {
		t.Fatalf("connect: %s at %s: %s", made.Status, made.Step, value(made.Code))
	}
	e.linked("connected")
	e.quits(client)

	restarted := fx.next(t, client)
	restarted.linked("restarted")
	release = hold()
	resuming := restarted.askResume()
	fx.begun(t, 2)
	restarted.linked("resuming")
	release()
	if got := data[wire.ComputerResumeSignalled](t, "ComputerResumeSignalled", restarted.outcome(resuming)); value(got.Outcome) != "started" {
		t.Fatalf("the resume: %s %s", got.Status, value(got.Outcome))
	}
	restarted.linked("resumed")

	health, _ := restarted.reads(restarted.session(""))
	pid, err := strconv.Atoi(strings.TrimPrefix(health.ExpectedInstanceId, standInPrefix))
	must(t, err)
	release = hold()
	must(t, syscall.Kill(pid, syscall.SIGKILL))
	gone(t, fx.runs(t)[1])
	number := 0
	until(t, "the recovery's client", func() bool {
		number++
		restarted.ok("computer.connector.signal", wire.ComputerConnectorSignal{Kind: "sample"}, "sample-"+strconv.Itoa(number))
		time.Sleep(20 * time.Millisecond)
		return len(fx.runs(t)) >= 3
	})
	restarted.linked("recovering")
	release()
	restarted.runsOn()
	restarted.linked("recovered")
	restarted.quits(client)

	stopped := fx.next(t, client)
	release = hold()
	resuming = stopped.askResume()
	fx.begun(t, 4)
	if got := data[wire.ComputerConnectorStopped](t, "ComputerConnectorStopped",
		stopped.ok("computer.connector.stop", wire.ComputerConnectorStop{Kind: "owner"}, "stop")); got.Status != "done" {
		t.Fatalf("the owner's Stop: %s %s", got.Status, value(got.Code))
	}
	stopped.outcome(resuming)
	release()
	stopped.linked("stopped-during-resume")
	stopped.connects("connect-again")
	stopped.quits(client)

	held := fx.next(t, client)
	// The launch's folder check ends before the update takes the authority.
	checked := data[wire.FolderWithdrawAnswer](t, "FolderWithdrawAnswer",
		held.ok("computer.folder.withdraw", wire.Empty{}, "check-held"))
	update := data[wire.ComputerAuthorityHeld](t, "ComputerAuthorityHeld",
		held.ok("computer.authority.hold", wire.ComputerAuthorityHold{Kind: "update"}, "hold"))
	if update.Status != "done" {
		t.Fatalf("the hold: %s %s", update.Status, value(update.Code))
	}
	launch := wire.ComputerResumeLaunch{PreviousRunClean: true,
		Environment: "installed", BuildEnvironment: "installed", Settled: checked.Settled}
	got := data[wire.ComputerResumeSignalled](t, "ComputerResumeSignalled", held.ok("computer.resume.signal",
		wire.ComputerResumeSignal{Kind: "launch", Launch: &launch}, "launch"))
	if value(got.Outcome) != "waiting" {
		t.Fatalf("a launch under a hold: %s %s", got.Status, value(got.Outcome))
	}
	held.linked("held")
	held.ok("computer.authority.release", wire.ComputerAuthorityRelease{Id: *update.Id}, "release")
	// An answered command has the owed start asked again without its delay.
	held.ok("computer.resume.signal", wire.ComputerResumeSignal{Kind: "answered"}, "answered")
	held.runsOn()
	held.linked("resumed")

	// A force quit is the end of the engine with nothing asked of it.
	held.kill(t)
	ran := fx.runs(t)
	gone(t, ran[len(ran)-1])
	crashed := fx.next(t, client)
	if got := crashed.launches("launch", wire.ComputerResumeLaunch{}); value(got.Outcome) != "skipped" {
		t.Fatalf("the launch after a force quit: %s %s", got.Status, value(got.Outcome))
	}
	crashed.linked("force-quit")
	crashed.quitsFresh(client)
}
