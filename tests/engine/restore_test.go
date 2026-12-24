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
	refused := e.changed(e.ok("computer.authority.change", fx.access("write"), "widen"))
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

// After a refused narrowing the approval stays withdrawn until the owner writes
// again, also where that write changes nothing that is served.
func TestTheOwnersNextWritePublishesAfterARefusedNarrowing(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes past the folder's mode")
	}
	t.Parallel()
	fx := newFixture(t)
	fx.write(t, "workspace/status.txt", before)
	e := fx.start(t)
	e.approve(fx.workspace, "write")

	must(t, os.Chmod(fx.state, 0o500))
	t.Cleanup(func() { _ = os.Chmod(fx.state, 0o700) })
	refused := e.changed(e.ok("computer.authority.change", fx.access("read"), "narrow"))
	must(t, os.Chmod(fx.state, 0o700))
	if refused.Status != "refused" || refused.State.Served != "none" {
		t.Fatalf("the refused write: %s %s, served %s", refused.Status, value(refused.Code), refused.State.Served)
	}
	// Nothing comes back by itself.
	state := data[wire.SettingsDocumentState](t, "SettingsDocumentState", e.ok("computer.settings.document.next",
		wire.SettingsDocumentNext{After: refused.State.Sequence, DeadlineMillis: strconv.FormatInt(time.Now().Add(time.Second).UnixMilli(), 10)}, ""))
	if state.Served != "none" {
		t.Fatalf("served after a refused narrowing: %+v", state)
	}

	made := e.authority("again", fx.access("write"))
	if made.State.Served != "granted" {
		t.Fatalf("the owner's write published nothing: %+v", made.State)
	}
	c := e.connect()
	c.discover()
	if got := c.read("status.txt"); got.Text != before {
		t.Fatalf("read: %q", got.Text)
	}
	e.close(c, "close-again")
	e.stop(t)
}

// access is the owner's change of the right over the approved folder.
func (fx *fixture) access(allowed string) wire.ComputerAuthorityChange {
	return wire.ComputerAuthorityChange{
		Command: `{"kind":"computer.update-access","workspaceId":"` + fx.folder + `","access":"` + allowed + `"}`,
		Change: &wire.SettingsDocumentChange{Kind: "access", Now: "2026-12-23T00:00:00.000Z",
			Input: `{"workspaceId":"` + fx.folder + `","access":"` + allowed + `"}`}}
}
