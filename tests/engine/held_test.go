//go:build darwin || linux

package engine

import (
	"os"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// The known limit: what the owner took back and the settings could not take is
// held by the running core only. Nothing of it is stored, so after a restart the
// launch connects from the saved settings, which still give it.
func TestARestartLosesWhatWasNotWritten(t *testing.T) {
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

			next := fx.start(t)
			next.publish("publish-next")
			next.push(client, false)
			resumed := next.resumes("launch", true)
			if ran := len(fx.runs(t)); ran != 2 {
				t.Fatalf("clients run by the launch: %d, %s %s", ran, resumed.Status, value(resumed.Outcome))
			}
			next.end(t)
		})
	}
}
