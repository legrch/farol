//go:build darwin || linux

package engine

import (
	"os"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// What the owner took back and the settings could not take stays held through a
// restart: the launch connects nothing from the saved settings, which still give
// it, until the owner's own Start.
func TestWhatWasNotWrittenStaysHeldThroughARestart(t *testing.T) {
	t.Parallel()
	for name, reduce := range map[string]func(*testing.T, *fixture, *engine){
		"a folder taken away": func(t *testing.T, fx *fixture, e *engine) {
			got := e.changed(e.ok("computer.authority.change", fx.takeAway(), "take-away"))
			if got.Status != "refused" || value(got.Code) != "SETTINGS_WRITE_FAILED" || !got.Stopped {
				t.Fatalf("the change: %s %s", got.Status, value(got.Code))
			}
		},
		"a Disconnect": func(t *testing.T, _ *fixture, e *engine) {
			until := deadline()
			got := data[wire.ComputerConnectorStopped](t, "ComputerConnectorStopped",
				e.ok("computer.connector.stop", wire.ComputerConnectorStop{Kind: "owner", DeadlineMillis: &until}, "disconnect"))
			if got.Status != "unknown" {
				t.Fatalf("the Disconnect: %s %s", got.Status, value(got.Code))
			}
		},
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
			// The settings take their folder only as they made it: no write of
			// them lands.
			must(t, os.Chmod(fx.state, 0o500))
			t.Cleanup(func() { _ = os.Chmod(fx.state, 0o700) })
			reduce(t, fx, e)
			must(t, os.Chmod(fx.state, 0o700))
			if e.connection().Running || len(fx.runs(t)) != 1 {
				t.Fatal("the running core connects after it was taken back")
			}
			e.quits(client)

			launch := func() (*engine, string) {
				next := fx.start(t)
				next.publish("publish-next")
				next.push(client, false)
				resumed := next.resumes("launch", true)
				return next, resumed.Status + " " + value(resumed.Outcome)
			}
			next, got := launch()
			if got != "done start-refused" || len(fx.runs(t)) != 1 || next.connection().Running {
				t.Fatalf("the launch connected or was not refused: %s", got)
			}
			next.quitsFresh(client)
			owner, got := launch()
			if got != "done skipped" || len(fx.runs(t)) != 1 {
				t.Fatalf("the next launch: %s", got)
			}
			if got := owner.starts("start", "owner"); got != "done" {
				t.Fatal("the owner's own start:", got)
			}
			owner.quitsFresh(client)
			last, got := launch()
			if got != "done started" {
				t.Fatalf("the launch after the owner's start: %s", got)
			}
			last.end(t)
		})
	}
}
