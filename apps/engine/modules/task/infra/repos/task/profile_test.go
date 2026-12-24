package task

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestProfileHandsOutTheOriginalOwnerAndRoute(t *testing.T) {
	j, _ := filesystemFixture(t)
	p := &Profile{Journal: j}
	if o, err := p.Owner(""); o != nil || !errors.Is(err, task.ErrInvalid) {
		t.Fatal(o, err)
	}
	owner, err := p.Owner("task")
	if err != nil {
		t.Fatal(err)
	}
	// The handle is comparable and names the original Owner, not the Task ID.
	other, err := p.Owner("task")
	if err != nil || owner == other || owner != owner {
		t.Fatal("handle identity is not the original Owner", err)
	}
	foreign := ownerSelection()
	foreign.TaskID = "other"
	if route, err := owner.Select(foreign); route != nil || !errors.Is(err, task.ErrIdentity) {
		t.Fatal("refused selection returned a handle", route, err)
	}
	route, err := owner.Select(ownerSelection())
	if err != nil {
		t.Fatal(err)
	}
	if original := ProfileRoute(route); original == nil || repo.SelectedJournal(original) != route || original.Selection() != ownerSelection() {
		t.Fatal("original route lost", original)
	}
	if ProfileRoute(nil) != nil {
		t.Fatal("absent route became concrete")
	}
}

func TestProfileRetiresOnlyWhatItWasGiven(t *testing.T) {
	if err := (&Profile{}).Close(); err != nil {
		t.Fatal(err)
	}
	unknown := errors.New("release unknown")
	calls := 0
	p := &Profile{Retire: func() error { calls++; return unknown }}
	if err := p.Close(); err != unknown || calls != 1 {
		t.Fatal(err, calls)
	}
}

func TestProfileReportsTheJournalItCannotRead(t *testing.T) {
	j, m := filesystemFixture(t)
	p := &Profile{Journal: j}
	if p.Unreadable() {
		t.Fatal("fresh journal unreadable")
	}
	m.unreadable = true
	_, _ = j.Read(filesystemCtx, "task")
	if !p.Unreadable() {
		t.Fatal("read failure not reported")
	}
}

// Another journal than the filesystem one lists nothing, and says so.
func TestProfileListsOnlyAJournalThatCan(t *testing.T) {
	j, _ := filesystemFixture(t)
	filesystemLaunch(t, j, task.Codex)
	var profile repo.ProfileJournal = &Profile{Journal: j}
	if rows, err := profile.List(filesystemCtx); err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	if op, err := profile.Lookup(filesystemCtx, "create"); err != nil || op == nil || op.Intent.TaskID != "task" {
		t.Fatal(op, err)
	}
	if v, err := profile.Read(filesystemCtx, "task"); err != nil || v == nil || v.Task.ID != "task" {
		t.Fatal(v, err)
	}
	bare := &Profile{Journal: struct{ repo.AdmissionJournal }{j}}
	if rows, err := bare.List(filesystemCtx); rows != nil || !errors.Is(err, task.ErrUnavailable) {
		t.Fatal(rows, err)
	}
}
