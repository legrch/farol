//go:build darwin || linux

package engine

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// What an update's hold of the authority waits for and what it keeps out.

const inProgress = "refused AUTHORITY_CHANGE_IN_PROGRESS"

// updates says whether an update has closed the desktop's admission.
func (e *engine) updates(client tunnel, closed bool) {
	e.t.Helper()
	e.recovers()
	e.pushes++
	count := strconv.Itoa(e.pushes)
	e.ok("computer.desktop.facts", wire.ComputerDesktopFactsRequest{Counter: count, Update: closed, Fresh: e.fresh,
		Resources: &wire.ComputerDesktopResources{Executable: client.executable.Path, Directory: filepath.Join(e.fx.root, "tmp"),
			Home: &client.host.Home, Temp: &client.host.Temp, Client: &client.executable}}, "push-"+count)
}

// asksHold asks for the update's hold.
func (e *engine) asksHold(operation string) wire.ComputerAuthorityHeld {
	e.t.Helper()
	return data[wire.ComputerAuthorityHeld](e.t, "ComputerAuthorityHeld",
		e.ok("computer.authority.hold", wire.ComputerAuthorityHold{Kind: "update"}, operation))
}

// held is a hold that was granted; free gives it back.
func (e *engine) held(operation string) (free func()) {
	e.t.Helper()
	got := e.asksHold(operation)
	if got.Status != "done" || got.Id == nil {
		e.t.Fatalf("the hold %s: %s %s by %s", operation, got.Status, value(got.Code), value(got.HeldBy))
	}
	return func() {
		e.t.Helper()
		e.ok("computer.authority.release", wire.ComputerAuthorityRelease{Id: *got.Id}, operation+"-release")
	}
}

// checked is a run with one writable folder that was checked, which an edit of
// the window, a command and a start without the owner need.
func checked(t *testing.T) (*fixture, *engine, string) {
	t.Helper()
	fx := newFixture(t)
	file := fx.write(t, "workspace/status.txt", before)
	e := fx.start(t)
	e.approve(fx.workspace, "write")
	if runtime.GOOS == "linux" {
		allowCommands(e)
	} else {
		e.authority("verify-folder", wire.ComputerAuthorityChange{Command: `{"kind":"computer.verify-workspace","workspaceId":"` + fx.folder + `"}`,
			Verify: &wire.ComputerAuthorityVerify{WorkspaceId: fx.folder}})
	}
	return fx, e, file
}

// Go counts each of these and refuses the hold over any of them, until it ended.
func TestTheEngineRefusesAnUpdateHoldOverTheWorkItCounts(t *testing.T) {
	t.Parallel()
	fx, e, _ := checked(t)
	client := fx.standIn(t)
	waits := func(over string) {
		t.Helper()
		if got := e.asksHold(over); got.Status != "refused" || value(got.Code) != "UPDATE_WORK_PENDING" || got.Id != nil || got.HeldBy != nil {
			t.Fatalf("the hold %s: %s %s by %s", over, got.Status, value(got.Code), value(got.HeldBy))
		}
	}
	for _, kind := range []string{"chatgpt-task", "codex-host-task", "workspace-mutation"} {
		entered := data[wire.ComputerDesktopEnterResponse](t, "ComputerDesktopEnterResponse",
			e.ok("computer.desktop.enter", wire.ComputerDesktopEnterRequest{Kind: kind, OperationId: kind}, "enter-"+kind))
		if entered.Admission != "entered" {
			t.Fatal(kind, entered.Admission)
		}
		waits("over-" + kind)
		e.ok("computer.desktop.leave", wire.ComputerDesktopLeaveRequest{OperationId: kind}, "leave-"+kind)
		e.held("after-" + kind)()
	}
	e.pushed(client, false, true)
	waits("over-configuring")
	e.pushed(client, false, false)
	e.held("after-configuring")()
	e.end(t)
}

// Everything that asks for the authority is refused under the hold, before and
// after the desktop closed: nothing is written and no client runs. After the
// release each is made.
func TestUnderAnUpdateHoldNothingThatNeedsTheAuthorityBegins(t *testing.T) {
	t.Parallel()
	fx, e, _ := checked(t)
	client := fx.standIn(t)
	e.push(client, false)
	e.choose(client)
	e.connects("connect")
	if got := e.stops("disconnect"); got != "done" {
		t.Fatal("the Disconnect:", got)
	}
	ran := len(fx.runs(t))
	attempts := map[string]func(operation string) string{
		"a change": func(operation string) string {
			made := e.changed(e.ok("computer.authority.change", command("computer.rename", "rename", map[string]any{"name": "Studio"}), operation))
			return strings.TrimSpace(made.Status + " " + value(made.Code))
		},
		"a start": func(operation string) string { return e.starts("start", operation) },
		"a new key": func(operation string) string {
			made := data[wire.ComputerConnectorConnected](t, "ComputerConnectorConnected", e.ok("computer.connector.connect", saved, operation))
			return strings.TrimSpace(made.Status + " " + value(made.Code))
		},
		// It withdraws the folders that are gone before it starts.
		"a first start": func(operation string) string { return e.starts("launch", operation) },
		"a publication": func(operation string) string {
			made := data[wire.SettingsDocumentAnswer](t, "SettingsDocumentAnswer", e.ok("computer.settings.document.publish", wire.Empty{}, operation))
			return strings.TrimSpace(made.Status + " " + value(made.Code))
		},
	}
	for _, closed := range []bool{false, true} {
		moment := " under the hold"
		if closed {
			moment = " under the hold of a closed desktop"
			e.updates(client, true)
		}
		free := e.held("hold" + strconv.FormatBool(closed))
		kept := fx.saved(t)
		for name, attempt := range attempts {
			if got := attempt(strings.ReplaceAll(name+moment, " ", "-")); got != inProgress {
				t.Errorf("%s%s: %q", name, moment, got)
			}
		}
		if !bytes.Equal(fx.saved(t), kept) || len(fx.runs(t)) != ran {
			t.Errorf("something was left%s: %d clients ran, %d before", moment, len(fx.runs(t)), ran)
		}
		if seen := e.connection(); seen.Running || seen.Starting || seen.Unresolved {
			t.Errorf("the connector%s: %+v", moment, seen)
		}
		free()
	}
	e.updates(client, false)
	for _, name := range []string{"a publication", "a change", "a first start", "a start"} {
		if got := attempts[name](strings.ReplaceAll(name, " ", "-") + "-after"); got != "done" {
			t.Errorf("%s after the release: %q", name, got)
		}
		if name == "a first start" {
			if got := e.stops("disconnect-after"); got != "done" {
				t.Fatal("the Disconnect of the first start:", got)
			}
		}
	}
	e.end(t)
}

// The launch withdraws the check of a folder that is gone under the authority: a
// hold keeps it out, and then nothing is written and nothing resumes. After the
// release the first start of a host without a window withdraws it.
func TestALaunchWithdrawsNoFolderUnderAnUpdateHold(t *testing.T) {
	t.Parallel()
	fx, e, _ := checked(t)
	client := fx.standIn(t)
	e.push(client, false)
	keeps := func() bool {
		var held struct {
			Computer struct {
				Workspaces []struct {
					AccessCheck *struct{} `json:"accessCheck"`
				}
			}
		}
		must(t, json.Unmarshal(fx.saved(t), &held))
		return len(held.Computer.Workspaces) == 1 && held.Computer.Workspaces[0].AccessCheck != nil
	}
	if !keeps() {
		t.Fatal("the folder was not checked")
	}
	must(t, os.Rename(fx.workspace, fx.workspace+"-gone"))
	free := e.held("hold")
	kept := fx.saved(t)
	got := e.launches("launch", wire.ComputerResumeLaunch{PreviousRunClean: true})
	if found := got.Folders; found == nil || value(found.Code) != "AUTHORITY_CHANGE_IN_PROGRESS" || found.Vanished != 0 || found.Withdrawn || value(got.Outcome) == "started" {
		t.Fatalf("a launch under the hold: %s %s %+v", got.Status, value(got.Outcome), found)
	}
	if first := e.starts("launch", "first-held"); first != inProgress {
		t.Fatalf("a first start under the hold: %q", first)
	}
	if !bytes.Equal(fx.saved(t), kept) {
		t.Fatal("something was written under the hold")
	}
	free()
	// The one launch was made: it withdraws nothing later.
	if again := e.launches("launch-again", wire.ComputerResumeLaunch{PreviousRunClean: true}); again.Folders != nil || !keeps() {
		t.Fatalf("a second launch: %+v", again.Folders)
	}
	e.starts("launch", "first")
	if keeps() {
		t.Fatal("the check of a folder that is gone was kept")
	}
	e.end(t)
}

// An edit that the owner confirms in the window is kept out by the hold, with the
// desktop's push and without it. The refused one leaves the file, the journal and
// the preview as they were: the same edit is made after the release.
func TestAnEditOfTheWindowIsKeptOutByTheUpdateHold(t *testing.T) {
	t.Parallel()
	fx, e, file := checked(t)
	client := fx.standIn(t)
	previews := func(operation string) string {
		t.Helper()
		e.ok("computer.folder.prepare", wire.FolderPrepareRequest{WorkspaceId: fx.folder}, "prepare-"+operation)
		shown := data[wire.FolderPreviewAnswer](t, "FolderPreviewAnswer", e.ok("computer.folder.preview",
			wire.FolderPreviewRequest{WorkspaceId: fx.folder, Answer: "chosen", Path: &file}, "preview-"+operation))
		if shown.Preview == nil {
			t.Fatalf("preview: %s %s", shown.Status, value(shown.Code))
		}
		return shown.Preview.OperationId
	}
	applies := func(edit, old, next, operation string) string {
		t.Helper()
		made := data[wire.FolderMutationAnswer](t, "FolderMutationAnswer", e.ok("computer.folder.apply",
			wire.FolderApplyRequest{OperationId: edit, OldText: old, NewText: next, DeadlineMillis: soon(10 * time.Second)}, operation))
		return strings.TrimSpace(made.Status + " " + value(made.Code))
	}
	edit := previews("first")
	e.updates(client, true)
	free := e.held("hold")
	kept, journal := fx.saved(t), fx.journal(t)
	if got := applies(edit, "draft", "published", "apply-held"); got != "refused WORKSPACE_MUTATION_IN_PROGRESS" {
		t.Fatalf("an edit under the hold of a closed desktop: %q", got)
	}
	content(t, file, before)
	if !bytes.Equal(fx.saved(t), kept) || fx.journal(t) != journal {
		t.Fatal("the refused edit left something")
	}
	free()
	e.updates(client, false)
	if got := applies(edit, "draft", "published", "apply"); got != "done" {
		t.Fatalf("the same edit after the release: %q", got)
	}
	content(t, file, after)
	e.ok("computer.folder.acknowledge", wire.FolderResultRequest{OperationId: edit, DeadlineMillis: soon(10 * time.Second)}, "acknowledge")

	edit = previews("second")
	free = e.held("hold-alone")
	kept, journal = fx.saved(t), fx.journal(t)
	if got := applies(edit, "published", "draft", "apply-hold-alone"); got != "refused WORKSPACE_MUTATION_IN_PROGRESS" {
		t.Fatalf("an edit under the hold alone: %q", got)
	}
	content(t, file, after)
	if !bytes.Equal(fx.saved(t), kept) || fx.journal(t) != journal {
		t.Fatal("the edit refused by the hold alone left something")
	}
	free()
	if got := applies(edit, "published", "draft", "apply-released"); got != "done" {
		t.Fatalf("the second edit after the release: %q", got)
	}
	content(t, file, before)
	e.end(t)
}

// Nothing is changed for a chat under the hold and no command of it starts, with
// the desktop's push and without it, nor is a preference of the window saved. A
// refused one left nothing, and each is made after the release.
func TestTheConnectorAndThePreferencesAreKeptOutByTheUpdateHold(t *testing.T) {
	t.Parallel()
	fx, e, file := checked(t)
	client := fx.standIn(t)
	c := e.connect()
	c.discover()
	linux := runtime.GOOS == "linux" // the fence of a command here is the Linux one
	refused := func(what string, outcome wire.Outcome) {
		t.Helper()
		if outcome.Status != "refused" || value(outcome.Code) != "AUTHORITY_CHANGE_IN_PROGRESS" {
			t.Errorf("%s: %s %s", what, outcome.Status, value(outcome.Code))
		}
	}
	general := map[string]any{"openAtLaunch": "activity", "sidebarDefault": "rail", "activityDetail": "technical"}
	for _, closed := range []bool{false, true} {
		moment := "-" + strconv.FormatBool(closed)
		e.updates(client, closed)
		free := e.held("hold" + moment)
		kept, journal := fx.saved(t), fx.journal(t)
		refused("an edit", c.call("computer.workspace.edit", c.edit("status.txt", digest(before), "draft", "published"), "edit"+moment))
		refused("a write", c.call("computer.workspace.write", wire.ComputerConnectorWrite{Execution: c.opened.Execution, CallId: c.callID(),
			WorkspaceId: c.folder, RelativePath: "made.txt", Content: "made\n"}, "write"+moment))
		refused("a removal", c.call("computer.workspace.remove", wire.ComputerConnectorRemove{Execution: c.opened.Execution, CallId: c.callID(),
			WorkspaceId: c.folder, RelativePath: "status.txt", ExpectedSHA256: digest(before)}, "remove"+moment))
		if linux {
			refused("a command", c.command("command"+moment, "echo ran > made.txt"))
		}
		if got := e.recorded("general"+moment, "general", general); got != inProgress {
			t.Errorf("a preference: %q", got)
		}
		content(t, file, before)
		if _, err := os.Lstat(filepath.Join(fx.workspace, "made.txt")); !os.IsNotExist(err) {
			t.Error("a refused call made a file:", err)
		}
		if !bytes.Equal(fx.saved(t), kept) || fx.journal(t) != journal {
			t.Error("a refused call left something")
		}
		if got := c.read("status.txt"); got.Text != before {
			t.Errorf("a read under the hold: %q", got.Text)
		}
		free()
	}
	e.updates(client, false)
	mutated(t, c.call("computer.workspace.edit", c.edit("status.txt", digest(before), "draft", "published"), "edit-free"), "completed")
	content(t, file, after)
	if linux {
		if result, stdout, _ := ended(t, c, "command-free", "echo ran"); result.ExitCode == nil || *result.ExitCode != 0 || stdout != "ran\n" {
			t.Errorf("a command after the release: %+v %q", result, stdout)
		}
	}
	if got := e.recorded("general-free", "general", general); got != "done" {
		t.Errorf("a preference after the release: %q", got)
	}

	// Called off after its stop, the update gives the connection back.
	e.updates(client, true)
	free := e.held("hold-stop")
	c.ok("computer.member.leave", wire.ComputerMemberLeave{}, "")
	drained, journal := e.drains("update"), fx.journal(t)
	c.cutOff("computer.workspace.edit", c.edit("status.txt", digest(after), "published", "draft"), "edit-stopped")
	content(t, file, after)
	if fx.journal(t) != journal {
		t.Fatal("an edit after the update's stop is in the journal")
	}
	free()
	e.updates(client, false)
	if got := e.callsOff("called-off", drained); got != "started" {
		t.Fatal("the connection of the update that was called off:", got)
	}
	next := e.joins()
	next.calls = 1000
	next.discover()
	mutated(t, next.call("computer.workspace.edit", next.edit("status.txt", digest(after), "published", "draft"), "edit-after"), "completed")
	content(t, file, before)
	e.end(t)
}

// heldOnceOver asks until the command that ended is counted as over.
func (e *engine) heldOnceOver(operation string) (free func()) {
	e.t.Helper()
	for deadline, asked := time.Now().Add(answerBound), 0; time.Now().Before(deadline); asked++ {
		got := e.asksHold(operation + "-" + strconv.Itoa(asked))
		if got.Status == "done" {
			return func() {
				e.t.Helper()
				e.ok("computer.authority.release", wire.ComputerAuthorityRelease{Id: *got.Id}, operation+"-release")
			}
		}
		if value(got.Code) != "UPDATE_WORK_PENDING" {
			e.t.Fatalf("the hold %s: %s %s", operation, got.Status, value(got.Code))
		}
		time.Sleep(20 * time.Millisecond)
	}
	e.t.Fatal("the ended command still keeps the hold", operation)
	return nil
}

// A command that runs on after its start was answered keeps the owner's update
// back, and goes on to its end.
func TestAnUpdateHoldIsRefusedOverARunningCommand(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "linux" {
		t.Skip("the fence of this test is the Linux one")
	}
	fx, e, _ := checked(t)
	c := e.connect()
	c.discover()
	started := c.command("running", "while [ ! -e go ]; do sleep 0.05; done; echo over > ended")
	if started.Status != "ok" {
		t.Fatalf("the command: %s %s", started.Status, value(started.Code))
	}
	if got := e.asksHold("hold"); got.Status != "refused" || value(got.Code) != "UPDATE_WORK_PENDING" || got.Id != nil {
		t.Fatalf("the hold over a command: %s %s", got.Status, value(got.Code))
	}
	fx.write(t, "workspace/go", "")
	if result, _, stderr := followed(t, c, "running", started); result.ExitCode == nil || *result.ExitCode != 0 {
		t.Fatalf("the command after the refused hold: %+v %s", result, stderr)
	}
	content(t, filepath.Join(fx.workspace, "ended"), "over\n")
	e.heldOnceOver("hold-after")()
	e.end(t)
}

// A desktop that closed before it asked, at Quit or to give the earlier version
// back, is held over a running command. The update's stop answers once the command
// is gone.
func TestTheUpdatesStopWaitsForTheCommandItEnds(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the fence of this test is the Linux one")
	}
	for _, quit := range []bool{false, true} {
		t.Run("quit "+strconv.FormatBool(quit), func(t *testing.T) {
			t.Parallel()
			fx, e, _ := checked(t)
			client := fx.standIn(t)
			c := e.connect()
			c.discover()
			if started := c.command("running", "while :; do echo beat >> beats; sleep 0.02; done"); started.Status != "ok" {
				t.Fatalf("the command: %s %s", started.Status, value(started.Code))
			}
			beats := filepath.Join(fx.workspace, "beats")
			for deadline := time.Now().Add(answerBound); ; time.Sleep(10 * time.Millisecond) {
				if seen, err := os.ReadFile(beats); err == nil && len(seen) > 0 {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("the command does not run")
				}
			}
			if quit {
				e.push(client, true)
			} else {
				e.updates(client, true)
			}
			free := e.held("hold")
			c.ok("computer.member.leave", wire.ComputerMemberLeave{}, "")
			e.drains("update")
			left, err := os.ReadFile(beats)
			must(t, err)
			time.Sleep(300 * time.Millisecond)
			if later, err := os.ReadFile(beats); err != nil || !bytes.Equal(later, left) {
				t.Fatal("the command went on after the update's stop", err)
			}
			free()
			e.end(t)
		})
	}
}

// A command that starts as the hold is asked for either keeps it back or is
// refused: never are both granted.
func TestACommandRacingTheUpdateHold(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "linux" {
		t.Skip("the fence of this test is the Linux one")
	}
	fx, e, _ := checked(t)
	c := e.connect()
	c.discover()
	ran, held := 0, 0
	for round := range 24 {
		name := strconv.Itoa(round)
		first := e.heldOnceOver("before-" + name)
		if round%2 == 0 {
			first()
		}
		asked := c.start("computer.process.start", wire.ComputerConnectorProcessStart{Execution: c.opened.Execution, CallId: c.callID(),
			WorkspaceId: c.folder, RelativeCwd: ".", Write: true,
			Command: "echo ran > ran-" + name + "; while [ ! -e go-" + name + " ]; do sleep 0.02; done"}, "command-"+name)
		time.Sleep(time.Duration(round/2) * time.Millisecond)
		if round%2 != 0 {
			first()
		}
		hold := e.asksHold("hold-" + name)
		started := c.outcome(asked)
		switch {
		case started.Status == "ok" && hold.Status == "refused" && value(hold.Code) == "UPDATE_WORK_PENDING":
			ran++
			fx.write(t, "workspace/go-"+name, "")
			if result, _, stderr := followed(t, c, "command-"+name, started); result.ExitCode == nil || *result.ExitCode != 0 {
				t.Fatalf("the command that kept the hold back: %+v %s", result, stderr)
			}
		case started.Status == "refused" && value(started.Code) == "AUTHORITY_CHANGE_IN_PROGRESS":
			held++
			if _, err := os.Lstat(filepath.Join(fx.workspace, "ran-"+name)); !os.IsNotExist(err) {
				t.Fatal("a refused command ran:", err)
			}
		default:
			t.Fatalf("round %d: the command %s %s, the hold %s %s", round, started.Status, value(started.Code), hold.Status, value(hold.Code))
		}
		if hold.Status == "done" {
			e.ok("computer.authority.release", wire.ComputerAuthorityRelease{Id: *hold.Id}, "free-"+name)
		}
	}
	t.Logf("%d commands ran, %d were refused", ran, held)
	e.end(t)
}

// A read holds no update back, and the hold ends no read: one under way is
// answered to its end, and another beside it. The hold is asked for twice and
// held once.
func TestAReadUnderWayAndASecondHoldLeaveTheUpdateHoldAsItIs(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	fx.write(t, "workspace/status.txt", before)
	fx.write(t, "workspace/slow.txt", strings.Repeat(strings.Repeat("a", 1000)+"\n", 4000))
	e := fx.start(t)
	e.approve(fx.workspace, "write")
	c := e.connect()
	c.discover()

	search := c.start("computer.workspace.search",
		c.target(map[string]any{"workspaceId": fx.folder, "relativePath": "slow.txt", "pattern": "a.{0,1000}z"}), "")
	e.updates(fx.standIn(t), true)
	free := e.held("hold")
	// The search runs for its five seconds: it is not answered yet.
	select {
	case early := <-c.responses:
		t.Fatalf("the search was over before the hold: %+v", early.Result)
	default:
	}
	second := e.asksHold("hold-again")
	if second.Status != "refused" || value(second.Code) != "AUTHORITY_CHANGE_IN_PROGRESS" || value(second.HeldBy) != "authority-change" || second.Id != nil {
		t.Fatalf("a second hold: %s %s by %s", second.Status, value(second.Code), value(second.HeldBy))
	}
	if got := c.read("status.txt"); got.Text != before {
		t.Fatalf("a read under the hold: %q", got.Text)
	}
	expired(t, c.outcome(search))
	free()
	e.held("hold-later")()
	e.end(t)
}

// The desktop's pipe closes while an update holds the authority: the hold ends
// with it, and the next engine refuses nothing for it.
func TestAPipeClosedUnderAnUpdateHoldLeavesNoHold(t *testing.T) {
	t.Parallel()
	fx, e, file := checked(t)
	client := fx.standIn(t)
	c := e.connect()
	c.discover()
	e.updates(client, true)
	e.held("hold")
	c.start("computer.member.observe", wire.Empty{}, "")
	e.goes(false, leavingBound)

	next, joined := again(t, fx)
	mutated(t, joined.call("computer.workspace.edit", joined.edit("status.txt", digest(before), "draft", "published"), "edit-next"), "completed")
	content(t, file, after)
	free := next.held("hold-next")
	free()
	joined.ok("computer.member.leave", wire.ComputerMemberLeave{}, "")
	if made := next.changed(next.ok("computer.authority.change", fx.takeAway(), "change-next")); made.Status != "done" {
		t.Fatalf("a change of the next engine: %s %s", made.Status, value(made.Code))
	}
	next.end(t)
}
