//go:build darwin || linux

package engine

import (
	"os"
	"strconv"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// A write that the disk refuses leaves the approval withdrawn. The window's
// asking publishes it again from the file, and the connector reads the folder as
// before.
func TestTheWindowsAskingServesAnApprovalAgainAfterARefusedWrite(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes past the folder's mode")
	}
	t.Parallel()
	fx := newFixture(t)
	fx.write(t, "workspace/status.txt", before)
	e := fx.start(t)
	publication := e.approve(fx.workspace, "read")
	listing := wire.ComputerSettingsListRequest{Publication: publication, WorkspaceId: fx.folder, RelativePath: "."}
	e.ok("computer.settings.list", listing, "")

	// The settings file is replaced in this directory, which takes no new name
	// for the time of the change.
	must(t, os.Chmod(fx.state, 0o500))
	t.Cleanup(func() { _ = os.Chmod(fx.state, 0o700) })
	refused := e.changed(e.ok("computer.authority.change", wire.ComputerAuthorityChange{
		Command: `{"kind":"computer.update-access","workspaceId":"` + fx.folder + `","access":"write"}`,
		Change: &wire.SettingsDocumentChange{Kind: "access", Now: "2026-12-23T00:00:00.000Z",
			Input: `{"workspaceId":"` + fx.folder + `","access":"write"}`}}, "widen"))
	must(t, os.Chmod(fx.state, 0o700))
	if refused.Status != "refused" || refused.State.Served != "none" {
		t.Fatalf("the refused write: %s %s, served %s", refused.Status, value(refused.Code), refused.State.Served)
	}
	e.refused("computer.settings.list", listing, "")

	state := refused.State
	for deadline := time.Now().Add(answerBound); state.Served != "granted"; {
		if time.Now().After(deadline) {
			t.Fatalf("the approval did not come back: %+v", state)
		}
		state = data[wire.SettingsDocumentState](t, "SettingsDocumentState", e.ok("computer.settings.document.next",
			wire.SettingsDocumentNext{After: state.Sequence, DeadlineMillis: strconv.FormatInt(time.Now().Add(time.Second).UnixMilli(), 10)}, ""))
	}
	if state.Publication == nil {
		t.Fatalf("served without a publication: %+v", state)
	}
	listing.Publication = *state.Publication
	e.ok("computer.settings.list", listing, "")

	c := e.connect()
	c.discover()
	if got := c.read("status.txt"); got.Text != before {
		t.Fatalf("read: %q", got.Text)
	}
	e.close(c, "close-restored")
	e.stop(t)
}
