//go:build darwin || linux

package engine

import (
	"os"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// What the owner took back and the settings could not take is not undone by a
// restart: the next launch connects nothing, and his own Start does.
func TestALaunchConnectsNothingOverWhatWasNotWritten(t *testing.T) {
	t.Parallel()
	for name, row := range map[string]struct {
		reduce func(*testing.T, *fixture, *engine)
		// runs is how many clients have run once the next engine launched.
		runs int
	}{
		"nothing taken back": {runs: 2},
		"a folder taken away": {runs: 1, reduce: func(t *testing.T, fx *fixture, e *engine) {
			got := e.changed(e.ok("computer.authority.change", fx.takeAway(), "take-away"))
			if got.Status != "refused" || value(got.Code) != "SETTINGS_WRITE_FAILED" || !got.Stopped {
				t.Fatalf("the change: %s %s", got.Status, value(got.Code))
			}
		}},
		"a Disconnect": {runs: 1, reduce: func(t *testing.T, _ *fixture, e *engine) {
			until := deadline()
			got := data[wire.ComputerConnectorStopped](t, "ComputerConnectorStopped",
				e.ok("computer.connector.stop", wire.ComputerConnectorStop{Kind: "owner", DeadlineMillis: &until}, "disconnect"))
			if got.Status != "unknown" {
				t.Fatalf("the Disconnect: %s %s", got.Status, value(got.Code))
			}
		}},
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
			if row.reduce != nil {
				// The settings take their folder only as they made it: no write
				// of them lands, and the launch root below stays writable.
				must(t, os.Chmod(fx.state, 0o500))
				t.Cleanup(func() { _ = os.Chmod(fx.state, 0o700) })
				row.reduce(t, fx, e)
				must(t, os.Chmod(fx.state, 0o700))
			}
			e.quits(client)

			next := fx.start(t)
			next.publish("publish-next")
			next.push(client, false)
			resumed := next.resumes("launch", true)
			if ran := len(fx.runs(t)); ran != row.runs {
				t.Fatalf("clients run by the launch: %d, %s %s", ran, resumed.Status, value(resumed.Outcome))
			}
			if row.runs == 1 {
				if got := next.starts("start", "owner"); got != "done" {
					t.Fatal("the owner's own start:", got)
				}
			}
			next.end(t)
		})
	}
}
