package engine

import (
	"path/filepath"
	"strconv"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"golang.org/x/sys/unix"
)

// What the owner took away, and is not known as saved and published, is served
// by no engine that takes the place of this one until he writes again.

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

// succeeded has the engine after a killed one serve nothing until the owner
// writes. withheld is what the desktop tells it.
func (fx *fixture) succeeded(t *testing.T, withheld *bool, write wire.ComputerAuthorityChange) {
	t.Helper()
	if withheld == nil || !*withheld {
		t.Fatal("the change is not said to be withheld")
	}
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
			fx.succeeded(t, made.State.Withheld, fx.excludes("secrets"))
		}) && more
	}
	if withheld == 0 {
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
	if removed.Status == "done" {
		t.Fatalf("a lost writer removed the folder: %+v", removed.State)
	}
	e.kill(t)
	fx.succeeded(t, removed.State.Withheld, fx.takeAway())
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
	faults.arm(&saving, failure{name: "SIGKILL", errno: unix.EIO, then: func(thread int) {
		_ = unix.Kill(thread, unix.SIGKILL)
		close(reached)
	}})
	e.start("computer.authority.change", fx.takeAway(), "remove")
	select {
	case <-reached:
	case <-time.After(answerBound):
		came, _ := faults.disarm()
		t.Fatal("the change came to no save: ", came)
	}
	faults.disarm()
	e.ended = true
	select {
	case <-e.exited:
	case <-time.After(answerBound):
		t.Fatal("the killed engine was not reaped")
	}
	_ = e.input.Close()
	if string(fx.saved(t)) != saved {
		t.Fatal("the change was saved")
	}
	unanswered := true
	fx.succeeded(t, &unanswered, fx.takeAway())
}
