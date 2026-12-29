package engine

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"golang.org/x/sys/unix"
)

// What the owner took away, and is not known as saved and published, is served
// by no engine that takes the place of this one until he settles it.

// A change withdraws the approval, then saves the settings and then writes the
// next approval.
var (
	saving      = step{"rename", "state/config.json", 1}
	publication = step{"create", "state/go-core/computer/.computer-access-*.tmp", 1}
)

// excludes leaves exactly these exclusions of the approved folder.
func (fx *fixture) excludes(paths ...string) wire.ComputerAuthorityChange {
	excluded := []string{}
	for _, path := range paths {
		excluded = append(excluded, filepath.Join(fx.workspace, path))
	}
	return command("computer.update-exclusions", "exclude",
		map[string]any{"workspaceId": fx.folder, "excludedPaths": excluded}, "workspaceId")
}

func lostChange(change wire.ComputerAuthorityChange) wire.SettingsDocumentPublish {
	return wire.SettingsDocumentPublish{Operations: &[]wire.SettingsOperation{{OperationId: "remove", Engine: 1, Sent: 1, Change: &change}}}
}

// succeeded has the engine after a killed one serve nothing until the owner
// settles it. left is the change that the desktop names to it.
func (fx *fixture) succeeded(t *testing.T, left, write wire.ComputerAuthorityChange) {
	t.Helper()
	next := fx.start(t)
	for _, operation := range []string{"publish", "publish-again"} {
		answer := data[wire.SettingsDocumentAnswer](t, "SettingsDocumentAnswer",
			next.call("computer.settings.document.publish", lostChange(left), operation))
		if answer.Settled != nil || answer.Status != "refused" || answer.State.Served != "none" || answer.State.Withheld == nil {
			t.Fatalf("published after the restart: %s, %+v", answer.Status, answer.State)
		}
	}
	next.push(fx.standIn(t), false)
	if made := next.authority("write", write); made.State.Withheld != nil {
		t.Fatalf("still withheld after the owner's write: %+v", made.State)
	}
	next.end(t)
}

// One exclusion in the place of another gives and takes, so it is not saved over
// a withdrawal that failed. The approval's file is read more than once: a change
// refused before its withdrawal leaves the approval served as it was, and what
// is neither saved nor served is withheld.
func TestAReplacedExclusionWhoseWithdrawalFailsStaysHeld(t *testing.T) {
	t.Parallel()
	withheld := 0
	for nth, more := 1, true; more; nth++ {
		more = t.Run("read "+strconv.Itoa(nth), func(t *testing.T) {
			fx := newFixture(t)
			faults := newDisk(t, fx)
			fx.write(t, "workspace/a/one.txt", before)
			fx.write(t, "workspace/secrets/two.txt", before)
			e := fx.start(t)
			e.approve(fx.workspace, "read", "a")
			saved := string(fx.saved(t))
			faults.arm(&step{"open", "state/go-core/computer/computer-access.json", nth}, ioError)
			made := e.changed(e.ok("computer.authority.change", fx.excludes("secrets"), "swap"))
			_, more = faults.disarm()
			t.Logf("%s %s, serves %s", made.Status, value(made.Code), made.State.Served)
			if string(fx.saved(t)) != saved || made.State.Served == "granted" {
				e.end(t)
				return
			}
			withheld++
			e.kill(t)
			if made.State.Withheld == nil {
				t.Fatal("the change is not said to be withheld")
			}
			fx.succeeded(t, fx.excludes("secrets"), fx.excludes("secrets"))
		}) && more
	}
	if withheld == 0 {
		t.Fatal("no read was the withdrawal's")
	}
}

// The withdrawal of a removal fails and then so does the rename of its settings,
// which the writer counts as sent. The old file still grants the folder, and
// neither this engine nor the next one serves it.
func TestARemovalWhoseWithdrawalAndSaveFailStaysHeld(t *testing.T) {
	t.Parallel()
	both := 0
	for nth, more := 1, true; more; nth++ {
		more = t.Run("read "+strconv.Itoa(nth), func(t *testing.T) {
			fx := newFixture(t)
			faults := newDisk(t, fx)
			e := fx.start(t)
			e.approve(fx.workspace, "read")
			saved, read := string(fx.saved(t)), false
			first := ioError
			// The next step to fail takes the place of the one that came.
			first.then = func(int) { read, faults.fail, faults.how, faults.fired = true, &saving, ioError, false }
			faults.arm(&step{"open", "state/go-core/computer/computer-access.json", nth}, first)
			made := e.changed(e.ok("computer.authority.change", fx.takeAway(), "remove"))
			_, fired := faults.disarm()
			more = read
			t.Logf("%s %s, serves %s", made.Status, value(made.Code), made.State.Served)
			e.kill(t)
			if !read || !fired {
				return
			}
			if string(fx.saved(t)) != saved || made.Status == "done" || made.State.Withheld == nil || fx.marked(t) == "" {
				t.Fatalf("%s %s, %+v, the mark %q", made.Status, value(made.Code), made.State, fx.marked(t))
			}
			if fx.stored(t)[fx.folder] != "" {
				both++
			}
			next, answer := fx.relaunched(t)
			closed(t, answer)
			next.end(t)
		}) && more
	}
	if both == 0 {
		t.Fatal("no read was the withdrawal's")
	}
}

// A publication that failed may serve, so the writer is lost and no later change
// is compared with anything.
func TestAFolderRemovedOverALostWriterStaysHeld(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	faults := newDisk(t, fx)
	e := fx.start(t)
	e.approve(fx.workspace, "read")
	faults.arm(&publication, ioError)
	// It gives more, so that nothing is withheld for it.
	widened := e.changed(e.ok("computer.authority.change", fx.access("write"), "widen"))
	if came, fired := faults.disarm(); !fired || widened.Status != "unknown" || widened.State.Document != nil || widened.State.Withheld != nil {
		t.Fatalf("the writer is not lost: %s %s, %+v; %v", widened.Status, value(widened.Code), widened.State, came)
	}
	removed := e.changed(e.ok("computer.authority.change", fx.takeAway(), "remove"))
	if removed.Status == "done" || removed.State.Withheld == nil {
		t.Fatalf("a lost writer removed the folder: %s, %+v", removed.Status, removed.State)
	}
	e.kill(t)
	fx.succeeded(t, fx.takeAway(), fx.takeAway())
}

// killedAt has the engine die at one step of a change and answers what the file
// held before it.
func killedAt(t *testing.T, fx *fixture, at step, change func(*fixture) wire.ComputerAuthorityChange) string {
	t.Helper()
	faults := newDisk(t, fx)
	e := fx.start(t)
	e.approve(fx.workspace, "read")
	saved := string(fx.saved(t))
	killAtWrite(t, e, faults, at, "computer.authority.change", change(fx), "remove")
	return saved
}

func killAtWrite(t *testing.T, e *engine, faults *disk, at step, method string, body any, operation string) {
	t.Helper()
	reached := make(chan struct{})
	faults.arm(&at, failure{name: "SIGKILL", errno: unix.EIO, then: func(thread int) {
		_ = unix.Kill(thread, unix.SIGKILL)
		close(reached)
	}})
	e.start(method, body, operation)
	select {
	case <-reached:
	case <-time.After(answerBound):
		came, _ := faults.disarm()
		t.Fatal("the change did not come to its step: ", came)
	}
	faults.disarm()
	e.ended = true
	select {
	case <-e.exited:
	case <-time.After(answerBound):
		t.Fatal("the killed engine was not reaped")
	}
	_ = e.input.Close()

}

// The engine is killed once the approval is withdrawn and before the settings
// are written. It says nothing any more: the desktop knows of the change without
// an answer and names it to the next engine. The owner makes it again or keeps
// what is saved.
func TestAChangeKilledBeforeItsSaveStaysHeld(t *testing.T) {
	t.Parallel()
	for name, write := range map[string]func(*fixture) wire.ComputerAuthorityChange{
		"made again": (*fixture).takeAway,
		"kept": func(*fixture) wire.ComputerAuthorityChange {
			return keeping()
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fx := newFixture(t)
			if saved := killedAt(t, fx, saving, (*fixture).takeAway); string(fx.saved(t)) != saved {
				t.Fatal("the change was saved")
			}
			fx.succeeded(t, fx.takeAway(), write(fx))
		})
	}
}

// The settings are written and the engine is killed before it answers. The next
// one finds the change in them: nothing is withheld and nothing is said.
func TestAChangeKilledAfterItsSaveIsHeldForNobody(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	if saved := killedAt(t, fx, publication, (*fixture).takeAway); string(fx.saved(t)) == saved {
		t.Fatal("the change was not saved")
	}
	next := fx.start(t)
	answer := data[wire.SettingsDocumentAnswer](t, "SettingsDocumentAnswer", next.call("computer.settings.document.publish",
		lostChange(fx.takeAway()), "publish"))
	if answer.Settled == nil || len(answer.Settled.Ids) != 1 || answer.Settled.Ids[0] != "remove" || answer.Status != "done" || answer.State.Withheld != nil || answer.State.Served == "granted" {
		t.Fatalf("%s %s, %+v", answer.Status, value(answer.Code), answer.State)
	}
	// The owner adds the folder again: nothing stands in the way.
	next.approve(fx.workspace, "read")
	next.end(t)
}

// An edit whose answer came too late is of unknown outcome, and holds the next
// edit until the folder is checked again.
func TestACheckOfTheFolderLetsTheNextEditGoAfterALostOne(t *testing.T) {
	t.Parallel()
	const approval, waits = "state/go-core/computer/computer-access.json", 10 * time.Second
	fx := newFixture(t)
	faults := newDisk(t, fx)
	file := fx.write(t, "workspace/status.txt", before)
	e := fx.start(t)
	e.approve(fx.workspace, "write")
	check := func(operation string) {
		t.Helper()
		e.authority(operation, wire.ComputerAuthorityChange{Command: `{"kind":"computer.verify-workspace","workspaceId":"` + fx.folder + `"}`,
			Verify: &wire.ComputerAuthorityVerify{WorkspaceId: fx.folder}})
	}
	prepares := func(operation string) string {
		t.Helper()
		return data[wire.FolderPreviewAnswer](t, "FolderPreviewAnswer",
			e.ok("computer.folder.prepare", wire.FolderPrepareRequest{WorkspaceId: fx.folder}, operation)).Status
	}
	// edits makes one confirmed edit and answers its operation and the reads of
	// the approval that came with it, of which it holds one, if any, for longer
	// than the edit is waited for.
	edits := func(old, next string, hold int) (operation string, made wire.FolderMutationAnswer, reads int) {
		t.Helper()
		if got := prepares("prepare-" + next); got != "done" {
			t.Fatalf("prepare %s: %s", next, got)
		}
		shown := data[wire.FolderPreviewAnswer](t, "FolderPreviewAnswer", e.ok("computer.folder.preview",
			wire.FolderPreviewRequest{WorkspaceId: fx.folder, Answer: "chosen", Path: &file}, "preview-"+next))
		if shown.Preview == nil {
			t.Fatalf("preview %s: %s %s", next, shown.Status, value(shown.Code))
		}
		within := waits
		if hold > 0 {
			within = time.Second
		}
		faults.arm(&step{"open", approval, hold}, failure{then: func(int) { time.Sleep(within + 200*time.Millisecond) }})
		made = data[wire.FolderMutationAnswer](t, "FolderMutationAnswer", e.ok("computer.folder.apply", wire.FolderApplyRequest{
			OperationId: shown.Preview.OperationId, OldText: old, NewText: next, DeadlineMillis: soon(within)}, "apply-"+next))
		came, fired := faults.disarm()
		if fired != (hold > 0) {
			t.Fatalf("held %d: %t; %v", hold, fired, came)
		}
		for _, at := range came {
			if at.kind == "open" && at.file == approval {
				reads++
			}
		}
		content(t, file, strings.Replace(before, "draft", next, 1))
		return shown.Preview.OperationId, made, reads
	}
	acknowledges := func(operation string) {
		t.Helper()
		if told := data[wire.FolderAnswer](t, "FolderAnswer", e.ok("computer.folder.acknowledge",
			wire.FolderResultRequest{OperationId: operation, DeadlineMillis: soon(waits)}, "acknowledge-"+operation)); told.Status != "done" {
			t.Fatalf("acknowledge: %s %s", told.Status, value(told.Code))
		}
	}
	check("check")
	operation, first, reads := edits("draft", "first", 0)
	if first.Status != "done" || reads == 0 {
		t.Fatalf("an edit: %s %s, %d reads of the approval", first.Status, value(first.Code), reads)
	}
	acknowledges(operation)
	// The last read of the approval is the one before the answer: the file and
	// the journal have the edit already.
	operation, lost, _ := edits("first", "second", reads)
	if lost.Status != "unknown" {
		t.Fatalf("the edit has an answer: %s %s", lost.Status, value(lost.Code))
	}
	e.ok("computer.folder.observe", wire.FolderResultRequest{OperationId: operation, DeadlineMillis: soon(waits)}, "observe")
	acknowledges(operation)
	if got := prepares("prepare-early"); got != "refused" {
		t.Fatal("an edit over the lost one:", got)
	}
	check("check-again")
	if _, made, _ := edits("second", "third", 0); made.Status != "done" || made.Mutation == nil {
		t.Fatalf("the edit after the check: %s %s", made.Status, value(made.Code))
	}
	// What the lost edit left is known, so the engine retires.
	e.stop(t)
}

// A guide first changes access, then commands, then verifies. The next
// engine compares even a guide that never arrived, without sending it again.
func TestGuideKilledAtEachWrite(t *testing.T) {
	for _, nth := range []int{0, 1, 2, 3} {
		t.Run(fmt.Sprint(nth), func(t *testing.T) {
			fx := newFixture(t)
			disk := newDisk(t, fx)
			e, req := withdrawing(t, fx, "both")
			if nth == 0 {
				e.kill(t)
			} else {
				at := saving
				at.nth = nth
				killAtWrite(t, e, disk, at, "computer.folder.guide", req, req.OperationId)
			}
			saved := fx.saved(t)
			next := fx.start(t)
			evidence := wire.SettingsDocumentPublish{Operations: &[]wire.SettingsOperation{{OperationId: req.OperationId, Engine: 1, Sent: 1, Guide: &req}}}
			a := data[wire.SettingsDocumentAnswer](t, "SettingsDocumentAnswer", next.call("computer.settings.document.publish", evidence, "next"))
			if nth < 3 {
				if a.Status != "refused" || a.State.Withheld == nil || a.State.Served != "none" || a.Settled != nil {
					t.Fatalf("write %d: %+v", nth, a)
				}
			} else if a.Status != "done" || a.State.Withheld != nil || a.Settled == nil {
				t.Fatalf("after both saves: %+v", a)
			}
			if string(fx.saved(t)) != string(saved) {
				t.Fatal("the guide wrote again")
			}
			next.end(t)
		})
	}
}
