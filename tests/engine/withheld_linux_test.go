package engine

import (
	"path/filepath"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"golang.org/x/sys/unix"
)

// What the owner took away, and is not known as saved and published, is served
// by no engine that takes the place of this one until he writes again.

// accessWrite is the nth writing of the approval that is served: a change
// withdraws it with the first and publishes the next one with the second.
func accessWrite(nth int) *step {
	return &step{"create", "state/go-core/computer/.computer-access-*.tmp", nth}
}

// excludes leaves exactly these exclusions of the approved folder.
func (fx *fixture) excludes(paths ...string) wire.ComputerAuthorityChange {
	excluded := []string{}
	for _, path := range paths {
		excluded = append(excluded, filepath.Join(fx.workspace, path))
	}
	return command("computer.update-exclusions", "exclude",
		map[string]any{"workspaceId": fx.folder, "excludedPaths": excluded}, "workspaceId")
}

// succeeded kills the engine and has the next one serve nothing until the owner
// writes. withheld is what the desktop tells that one.
func (fx *fixture) succeeded(t *testing.T, e *engine, withheld *bool, write wire.ComputerAuthorityChange) {
	t.Helper()
	if withheld == nil || !*withheld {
		t.Fatal("the change is not said to be withheld")
	}
	e.kill(t)
	next := fx.start(t)
	for _, operation := range []string{"publish", "publish-again"} {
		answer := data[wire.SettingsDocumentAnswer](t, "SettingsDocumentAnswer",
			next.call("computer.settings.document.publish", wire.SettingsDocumentPublish{Withheld: withheld}, operation))
		if answer.Status != "refused" || answer.State.Served != "none" || answer.State.Withheld == nil {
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
// a withdrawal that failed.
func TestAReplacedExclusionWhoseWithdrawalFailsStaysHeld(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	faults := newDisk(t, fx)
	fx.write(t, "workspace/a/one.txt", before)
	fx.write(t, "workspace/secrets/two.txt", before)
	e := fx.start(t)
	e.approve(fx.workspace, "read", "a")
	faults.arm(accessWrite(1), ioError)
	made := e.changed(e.ok("computer.authority.change", fx.excludes("secrets"), "swap"))
	if came, fired := faults.disarm(); !fired || made.Status == "done" || made.State.Served != "none" {
		t.Fatalf("the change: %s %s, serves %s; %v", made.Status, value(made.Code), made.State.Served, came)
	}
	fx.succeeded(t, e, made.State.Withheld, fx.excludes("secrets"))
}

// A publication that failed may serve, so the writer is lost and no later change
// is compared with anything.
func TestAFolderRemovedOverALostWriterStaysHeld(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	faults := newDisk(t, fx)
	e := fx.start(t)
	e.approve(fx.workspace, "read")
	faults.arm(accessWrite(2), ioError)
	renamed := e.changed(e.ok("computer.authority.change",
		command("computer.rename", "rename", map[string]any{"name": "Studio"}), "rename"))
	if came, fired := faults.disarm(); !fired || renamed.Status != "unknown" || renamed.State.Document != nil || renamed.State.Withheld != nil {
		t.Fatalf("the writer is not lost: %s %s, %+v; %v", renamed.Status, value(renamed.Code), renamed.State, came)
	}
	removed := e.changed(e.ok("computer.authority.change", fx.takeAway(), "remove"))
	if removed.Status == "done" {
		t.Fatalf("a lost writer removed the folder: %+v", removed.State)
	}
	fx.succeeded(t, e, removed.State.Withheld, fx.takeAway())
}

// The engine is killed once the approval is withdrawn and before the settings
// are written. It says nothing any more: the desktop knows of the change without
// an answer and tells the next engine.
func TestAChangeKilledBeforeItsSaveStaysHeld(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	faults := newDisk(t, fx)
	e := fx.start(t)
	e.approve(fx.workspace, "read")
	saved := string(fx.saved(t))
	reached := make(chan struct{})
	at := &step{"dirsync", "state/go-core/computer", 1}
	faults.arm(at, failure{name: "SIGKILL", then: func(thread int) {
		_ = unix.Kill(thread, unix.SIGKILL)
		close(reached)
	}})
	e.start("computer.authority.change", fx.takeAway(), "remove")
	select {
	case <-reached:
	case <-time.After(answerBound):
		came, _ := faults.disarm()
		t.Fatal("the change came to no withdrawal: ", came)
	}
	faults.disarm()
	if string(fx.saved(t)) != saved {
		t.Fatal("the change was saved")
	}
	unanswered := true
	fx.succeeded(t, e, &unanswered, fx.takeAway())
}
