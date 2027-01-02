//go:build darwin || linux

package engine

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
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
	listing := wire.ComputerSettingsListRequest{
		Publication:  publication,
		WorkspaceId:  fx.folder,
		RelativePath: ".",
	}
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
			wire.SettingsDocumentNext{
				After:          state.Sequence,
				DeadlineMillis: strconv.FormatInt(time.Now().Add(time.Second).UnixMilli(), 10),
			}, ""))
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

// After a refused narrowing the approval stays withdrawn until the owner makes it
// again or keeps the saved settings. Another write of his leaves it so, also one
// that names the right he took away.
func TestTheOwnersWordPublishesAfterARefusedNarrowing(t *testing.T) {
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
		wire.SettingsDocumentNext{
			After:          refused.State.Sequence,
			DeadlineMillis: strconv.FormatInt(time.Now().Add(time.Second).UnixMilli(), 10),
		}, ""))
	if state.Served != "none" {
		t.Fatalf("served after a refused narrowing: %+v", state)
	}

	if made := e.authority("other", fx.access("write")); made.State.Served != "none" || made.State.Withheld == nil {
		t.Fatalf("another write of the owner published it: %+v", made.State)
	}
	made := e.authority("keep", keeping())
	if made.State.Served != "granted" || made.State.Withheld != nil {
		t.Fatalf("the owner's word published nothing: %+v", made.State)
	}
	c := e.connect()
	c.discover()
	if got := c.read("status.txt"); got.Text != before {
		t.Fatalf("read: %q", got.Text)
	}
	e.close(c, "close-again")
	e.stop(t)
}

// Where the disk takes neither the change nor the mark of it, the answer says that
// only this engine withholds the access. The engine that takes its place in the
// same run is told that something is held, and serves nothing until the owner
// keeps what is saved.
func TestTheNextEngineKeepsARefusedNarrowingHeld(t *testing.T) {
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
	held := refused.State.Withheld
	if refused.Status != "refused" || value(refused.Code) != "SETTINGS_NOT_SAVED_HELD_UNTIL_RESTART" || held == nil || !*held {
		t.Fatalf("the refused write: %s %s, %+v", refused.Status, value(refused.Code), refused.State)
	}
	e.kill(t)

	next := fx.start(t)
	for _, body := range []wire.SettingsDocumentPublish{{Withheld: held}, {}} {
		answer := data[wire.SettingsDocumentAnswer](t, "SettingsDocumentAnswer",
			next.call("computer.settings.document.publish", body, "publish-"+strconv.FormatBool(body.Withheld != nil)))
		if answer.Status != "refused" || answer.State.Served != "none" || answer.State.Withheld == nil {
			t.Fatalf("published after the restart: %s, %+v", answer.Status, answer.State)
		}
	}
	next.push(fx.standIn(t), false)
	if made := next.authority("narrow-again", fx.access("read")); made.State.Withheld == nil {
		t.Fatalf("one change settled what nobody can name: %+v", made.State)
	}
	if made := next.authority("keep", keeping()); made.State.Served != "granted" || made.State.Withheld != nil {
		t.Fatalf("the owner's word published nothing: %+v", made.State)
	}
	next.end(t)
}

// A refused narrowing stays held while the owner's Stop has no answer, and the
// Stop that is confirmed afterwards publishes nothing of it, nor does anything
// but the change made again.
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
		wire.SettingsDocumentNext{
			After:          answer.State.Sequence,
			DeadlineMillis: soon(time.Second),
		}, ""))
	if state.Served != "none" {
		t.Fatalf("served after the Stop: %+v", state)
	}
	if made := next.authority("narrow-again", fx.access("read")); made.State.Served != "granted" {
		t.Fatalf("the owner's write published nothing: %+v", made.State)
	}
	next.end(t)
}

// The core that wrote an original Stop which has no answer publishes nothing
// for as long as it lives. The owner's settings are saved all the same, a write
// the disk refuses fences nothing, and the next core serves the file.
func TestSettingsAreSavedWhileAnOriginalStopIsPending(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes past the folder's mode")
	}
	t.Parallel()
	// A member that never leaves ends the change unconfirmed.
	fx, e, _ := changing(t, true)
	address := fx.runs(t)[0]
	// A change which only takes access away would pass the member by: one that
	// gives it leaves the original Stop.
	made := e.changed(e.ok("computer.authority.change", fx.another(t), "add"))
	if made.Status != "unknown" || fx.unfinished(t) == "" {
		t.Fatalf("the change: %s %s, the Stop %q", made.Status, value(made.Code), fx.unfinished(t))
	}
	e.readable("publish-pending")

	prefer := func(operation, open string) string {
		return e.recorded(operation, "general", map[string]any{
			"openAtLaunch":   open,
			"sidebarDefault": "rail",
			"activityDetail": "technical",
		})
	}
	if got := prefer("first", "activity"); got != "done" {
		t.Fatal("a preference while the Stop is pending:", got)
	}
	must(t, os.Chmod(fx.state, 0o500))
	t.Cleanup(func() { _ = os.Chmod(fx.state, 0o700) })
	if got := prefer("refused", "browser"); got != "refused SETTINGS_WRITE_FAILED" {
		t.Fatal("the write the folder refuses:", got)
	}
	must(t, os.Chmod(fx.state, 0o700))
	e.readable("publish-still-pending")
	if got := prefer("second", "computer"); got != "done" {
		t.Fatal("a preference after a refused write:", got)
	}
	if served, fault := e.served(); served != "none" {
		t.Fatal("served while the Stop is pending:", served, fault)
	}

	e.kill(t)
	gone(t, address)
	next := fx.start(t)
	state, document := next.publish("publish-next")
	var kept struct {
		General struct {
			OpenAtLaunch string
		} `json:"general"`
	}
	must(t, json.Unmarshal(document, &kept))
	if state.Served != "granted" || kept.General.OpenAtLaunch != "computer" {
		t.Fatalf("the next core serves %s: %s", state.Served, document)
	}
	next.end(t)
}

// served is what the window is shown to be served now.
func (e *engine) served() (string, string) {
	e.t.Helper()
	outcome := e.call("computer.settings.document.next", wire.SettingsDocumentNext{
		After:          "0",
		DeadlineMillis: soon(time.Second),
	}, "")
	if outcome.Status != "ok" {
		return "none", outcome.Status + " " + value(outcome.Code)
	}
	state := data[wire.SettingsDocumentState](e.t, "SettingsDocumentState", outcome)
	return state.Served, value(state.Error)
}

// recorded is a change of the document and what was answered.
func (e *engine) recorded(operation, kind string, input any) string {
	e.t.Helper()
	raw, err := json.Marshal(input)
	must(e.t, err)
	outcome := e.call("computer.settings.document.change", wire.SettingsDocumentChange{
		Kind:  kind,
		Now:   time.Now().UTC().Format("2006-01-02T15:04:05.000Z"),
		Input: string(raw),
	}, operation)
	if outcome.Status != "ok" {
		return strings.TrimSpace(outcome.Status + " " + value(outcome.Code))
	}
	answer := data[wire.SettingsDocumentAnswer](e.t, "SettingsDocumentAnswer", outcome)
	return strings.TrimSpace(answer.Status + " " + value(answer.Code))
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
		unbound bool
		gone    bool
		// broken has a saved Codex that fails its next check.
		broken bool
		write  func(folder string) wire.ComputerAuthorityChange
	}{
		"a check of a missing folder": {gone: true, write: verify},
		"a check that binds a folder": {unbound: true, write: verify},
		"a failed Codex check": {
			broken: true,
			write: func(string) wire.ComputerAuthorityChange {
				return wire.ComputerAuthorityChange{
					Command: `{"kind":"host.verify-codex"}`,
					Codex:   &wire.ComputerAuthorityCodex{},
				}
			},
		},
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
			other := value(e.authority("approve-second", wire.ComputerAuthorityChange{Command: `{"kind":"computer.add-workspace","access":"` + access + `"}`,
				Add: &wire.ComputerAuthorityAdd{
					Access: &access,
					Picked: &wire.FolderPicked{
						Answer: "chosen",
						Root:   &second,
						Label:  &label,
						Identity: &wire.FolderRootIdentity{
							Device: strconv.FormatUint(device, 10),
							Inode:  strconv.FormatUint(inode, 10),
						},
					},
				}}).WorkspaceId)
			if row.unbound {
				e.stop(t)
				fx.unbind(t, other)
				e = fx.start(t)
				// Nothing is published: an unbound folder cannot be served.
				e.push(fx.standIn(t), false)
			}

			if row.broken {
				e.authority("codex", fx.codexChoice(t))
				fx.breaksCodex(t, "chosen")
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
			if row.broken && (made.Codex == nil || value(made.Codex.Code) != "CODEX_HOST_PROBE_FAILED") {
				t.Fatalf("the check did not fail: %s %s %+v", made.Status, value(made.Code), made.Codex)
			}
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

// keeping is the owner's word that the saved settings are what he wants.
func keeping() wire.ComputerAuthorityChange {
	return wire.ComputerAuthorityChange{Command: `{"kind":"computer.keep-settings"}`,
		Change: &wire.SettingsDocumentChange{
			Kind:  "keep",
			Now:   "2026-12-23T00:00:00.000Z",
			Input: `{}`,
		}}
}

// publishesNext publishes as a new run of the app does and returns what is served.
// Only an unsaved removal is withheld then, until the owner keeps the saved
// settings.
func (e *engine) publishesNext(removed bool) (wire.SettingsDocumentState, []byte) {
	e.t.Helper()
	outcome := e.call("computer.settings.document.publish", wire.SettingsDocumentPublish{}, "publish-next")
	answer := data[wire.SettingsDocumentAnswer](e.t, "SettingsDocumentAnswer", outcome)
	if answer.State.Withheld == nil {
		return e.document(outcome)
	}
	if !removed || answer.Status != "refused" || answer.State.Served != "none" {
		e.t.Fatalf("withheld: %s %s, %+v", answer.Status, value(answer.Code), answer.State)
	}
	e.push(e.fx.standIn(e.t), false)
	e.authority("keep-next", keeping())
	return e.publish("publish-kept")
}

// withholds reports that the window is shown access that is withheld.
func (e *engine) withholds() bool {
	e.t.Helper()
	outcome := e.call("computer.settings.document.next", wire.SettingsDocumentNext{
		After:          "0",
		DeadlineMillis: soon(time.Second),
	}, "")
	return outcome.Status == "ok" && data[wire.SettingsDocumentState](e.t, "SettingsDocumentState", outcome).Withheld != nil
}

// access is the owner's change of the right over the approved folder.
func (fx *fixture) access(allowed string) wire.ComputerAuthorityChange {
	return wire.ComputerAuthorityChange{
		Command: `{"kind":"computer.update-access","workspaceId":"` + fx.folder + `","access":"` + allowed + `"}`,
		Change: &wire.SettingsDocumentChange{
			Kind:  "access",
			Now:   "2026-12-23T00:00:00.000Z",
			Input: `{"workspaceId":"` + fx.folder + `","access":"` + allowed + `"}`,
		}}
}

func withdrawing(t *testing.T, fx *fixture, which string) (*engine, wire.FolderGuideRequest) {
	t.Helper()
	e := fx.start(t)
	e.approve(fx.workspace, "write")
	allowCommands(e)
	e.authority("history", command("computer.update-git-history", "history", map[string]any{
		"workspaceId": fx.folder,
		"approved":    true,
	}, "workspaceId", "approved"))
	var before struct {
		Computer struct {
			Generation        uint64
			CommandGeneration uint64
			Commands          string
		}
		Connectors struct {
			SecureMcp struct {
				Generation uint64
				Credential string
			}
		}
	}
	must(t, json.Unmarshal(fx.saved(t), &before))
	read, none := "read", "none"
	req := wire.FolderGuideRequest{
		OperationId:         "guide",
		WorkspaceId:         fx.folder,
		Access:              &read,
		Commands:            &none,
		GitHistoryApproved:  new(false),
		Generation:          strconv.FormatUint(before.Computer.Generation, 10),
		ConnectorGeneration: strconv.FormatUint(before.Connectors.SecureMcp.Generation, 10),
		FolderIds:           []string{fx.folder},
		BuildId:             buildID,
		Credential:          before.Connectors.SecureMcp.Credential,
	}

	if which != "both" && which != "access" {
		req.Access = nil
	}
	if which != "both" && which != "commands" {
		req.Commands = nil
	} else {
		req.PreviousCommands = &before.Computer.Commands
		req.CommandGeneration = new(strconv.FormatUint(before.Computer.CommandGeneration, 10))
	}
	if which != "both" && which != "history" {
		req.GitHistoryApproved = nil
	}
	return e, req
}

// These boundaries work without a kernel file tracer. Even where all choices
// were saved the successor has only the evidence the window had at dispatch.
func TestLostGuideAcrossEngineDeath(t *testing.T) {
	for _, which := range []string{"access", "commands", "history", "both"} {
		for _, when := range []string{"before", "after"} {
			t.Run(which+"/"+when, func(t *testing.T) {
				fx := newFixture(t)
				e, req := withdrawing(t, fx, which)
				if when == "after" {
					progress := data[wire.FolderGuideAnswer](t, "FolderGuideAnswer", e.ok("computer.folder.guide", req, req.OperationId))
					until := time.Now().Add(answerBound)
					for progress.State == "running" && time.Now().Before(until) {
						time.Sleep(10 * time.Millisecond)
						progress = data[wire.FolderGuideAnswer](t, "FolderGuideAnswer", e.ok("computer.folder.guide.observe", wire.FolderObserveGuideRequest{OperationId: req.OperationId}, ""))
					}
					if progress.State != "done" {
						t.Fatalf("guide %s at %s: %s", progress.State, value(progress.Step), value(progress.Code))
					}
				}
				e.kill(t)
				before := fx.saved(t)
				next := fx.start(t)
				body := wire.SettingsDocumentPublish{Operations: &[]wire.SettingsOperation{{
					OperationId: req.OperationId,
					Engine:      1,
					Sent:        1,
					Guide:       &req,
				}}}
				got := data[wire.SettingsDocumentAnswer](t, "SettingsDocumentAnswer", next.call("computer.settings.document.publish", body, "publish"))
				if when == "before" {
					if got.Status != "refused" || got.State.Withheld == nil || got.State.Served != "none" || got.Settled != nil {
						t.Fatalf("open: %+v", got)
					}
					if which == "access" && (got.State.AccessStays == nil || got.State.AccessStays.Allowed != "writing") {
						t.Fatalf("missing folder: %+v", got.State)
					}
				} else if got.Status != "done" || got.State.Withheld != nil || got.Settled == nil {
					t.Fatalf("saved: %+v", got)
				}
				if !bytes.Equal(before, fx.saved(t)) {
					t.Fatal("the guide wrote again")
				}
				next.end(t)
			})
		}
	}
}
