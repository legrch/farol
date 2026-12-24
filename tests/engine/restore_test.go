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

// A refused narrowing stays held while the owner's Stop has no answer, and the
// Stop that is confirmed afterwards publishes nothing of it, nor does anything
// but the owner's next change.
func TestARefusedNarrowingStaysHeldThroughAStopConfirmedLater(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes past the folder's mode")
	}
	t.Parallel()
	// The next engine after a kill: the saved connection still reads as running,
	// so a Stop has something to record.
	fx, e, client := serving(t)
	e.kill(t)
	gone(t, fx.runs(t)[0])
	next := fx.start(t)
	next.publish("publish-next")
	next.push(client, false)

	must(t, os.Chmod(fx.state, 0o500))
	t.Cleanup(func() { _ = os.Chmod(fx.state, 0o700) })
	refused := next.changed(next.ok("computer.authority.change", fx.access("read"), "narrow"))
	if refused.Status != "refused" || refused.State.Served != "none" {
		t.Fatalf("the refused write: %s %s, served %s", refused.Status, value(refused.Code), refused.State.Served)
	}
	// A client that an earlier core left holds the tunnel's lock: the Stop has no
	// confirmation while it does.
	held := fx.left(t)
	if got := next.stops("stop-held"); got != "unknown CONNECTOR_EARLIER_CLIENT_ENDING" {
		t.Fatal("the stop beside the client:", got)
	}
	must(t, os.Chmod(fx.state, 0o700))
	must(t, held.Close())
	if got := next.stops("stop-after"); got != "done" {
		t.Fatal("the stop after the client ended:", got)
	}

	answer := data[wire.SettingsDocumentAnswer](t, "SettingsDocumentAnswer",
		next.call("computer.settings.document.publish", wire.Empty{}, "publish-after"))
	if answer.Status != "refused" || answer.State.Served != "none" {
		t.Fatalf("an asked publication after the Stop: %s %s, served %s", answer.Status, value(answer.Code), answer.State.Served)
	}
	state := data[wire.SettingsDocumentState](t, "SettingsDocumentState", next.ok("computer.settings.document.next",
		wire.SettingsDocumentNext{After: answer.State.Sequence, DeadlineMillis: soon(time.Second)}, ""))
	if state.Served != "none" {
		t.Fatalf("served after the Stop: %+v", state)
	}
	if made := next.authority("narrow-again", fx.access("read")); made.State.Served != "granted" {
		t.Fatalf("the owner's write published nothing: %+v", made.State)
	}
	next.end(t)
}

// A check writes when it fails and before it has succeeded, and so does the
// record of a failed Codex check: none of them is the owner's word on what a
// refused removal was to take away.
func TestAWriteThatConfirmsNothingKeepsARefusedRemovalHeld(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes past the folder's mode")
	}
	t.Parallel()
	verify := func(folder string) wire.ComputerAuthorityChange {
		return wire.ComputerAuthorityChange{Command: `{"kind":"computer.verify-workspace","workspaceId":"` + folder + `"}`,
			Verify: &wire.ComputerAuthorityVerify{WorkspaceId: folder}}
	}
	for name, row := range map[string]struct {
		// unbound saves the second folder without its identity, so that its check
		// binds it first; gone takes it from the disk.
		unbound, gone bool
		write         func(folder string) wire.ComputerAuthorityChange
	}{
		"a check of a missing folder": {gone: true, write: verify},
		"a check that binds a folder": {unbound: true, write: verify},
		"a failed Codex check": {write: func(string) wire.ComputerAuthorityChange {
			return wire.ComputerAuthorityChange{Command: `{"kind":"host.verify-codex"}`,
				Change: &wire.SettingsDocumentChange{Kind: "codexHostFailure", Now: "2026-12-23T00:00:00.000Z", Input: `{"failure":"unreachable"}`}}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fx := newFixture(t)
			second := filepath.Join(fx.root, "second")
			must(t, os.Mkdir(second, 0o700))
			e := fx.start(t)
			e.approve(fx.workspace, "read")
			device, inode := identity(t, second)
			access, label := "read", "Second"
			other := value(e.authority("approve-second", wire.ComputerAuthorityChange{Command: `{"kind":"computer.add-workspace"}`,
				Add: &wire.ComputerAuthorityAdd{Access: &access, Picked: &wire.FolderPicked{Answer: "chosen", Root: &second, Label: &label,
					Identity: &wire.FolderRootIdentity{Device: strconv.FormatUint(device, 10), Inode: strconv.FormatUint(inode, 10)}}}}).WorkspaceId)
			if row.unbound {
				e.stop(t)
				fx.unbind(t, other)
				e = fx.start(t)
				// Nothing is published: an unbound folder cannot be served.
				e.push(fx.standIn(t), false)
			}

			must(t, os.Chmod(fx.state, 0o500))
			t.Cleanup(func() { _ = os.Chmod(fx.state, 0o700) })
			refused := e.changed(e.ok("computer.authority.change", fx.takeAway(), "take-away"))
			must(t, os.Chmod(fx.state, 0o700))
			if refused.Status != "refused" || refused.State.Served != "none" {
				t.Fatalf("the refused removal: %s %s, served %s", refused.Status, value(refused.Code), refused.State.Served)
			}
			if row.gone {
				must(t, os.Remove(second))
			}
			made := e.changed(e.ok("computer.authority.change", row.write(other), "after"))
			if made.State.Served != "none" {
				t.Fatalf("served the removed folder again: %s %s, served %s", made.Status, value(made.Code), made.State.Served)
			}
			e.stop(t)
		})
	}
}

// unbind saves a folder without its identity, as a document of an earlier
// version holds it. No engine runs meanwhile.
func (fx *fixture) unbind(t *testing.T, folder string) {
	t.Helper()
	file := filepath.Join(fx.state, "config.json")
	raw, err := os.ReadFile(file)
	must(t, err)
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var document map[string]any
	must(t, decoder.Decode(&document))
	computer, _ := document["computer"].(map[string]any)
	workspaces, _ := computer["workspaces"].([]any)
	found := false
	for _, entry := range workspaces {
		if saved, _ := entry.(map[string]any); saved["workspaceId"] == folder {
			// What is bound to the identity goes with it.
			delete(saved, "rootIdentity")
			delete(saved, "continuity")
			delete(saved, "accessCheck")
			found = true
		}
	}
	if !found {
		t.Fatalf("no folder %s in %s", folder, raw)
	}
	raw, err = json.Marshal(document)
	must(t, err)
	must(t, os.WriteFile(file, raw, 0o600))
}

// access is the owner's change of the right over the approved folder.
func (fx *fixture) access(allowed string) wire.ComputerAuthorityChange {
	return wire.ComputerAuthorityChange{
		Command: `{"kind":"computer.update-access","workspaceId":"` + fx.folder + `","access":"` + allowed + `"}`,
		Change: &wire.SettingsDocumentChange{Kind: "access", Now: "2026-12-23T00:00:00.000Z",
			Input: `{"workspaceId":"` + fx.folder + `","access":"` + allowed + `"}`}}
}
