package admission

import (
	"errors"
	"testing"

	taskrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/task"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestProfileHandsOutTheOriginalOwnerAndRoute(t *testing.T) {
	j, _ := filesystemFixture(t)
	p := &Profile{
		Journal: j,
		NewStanding: func() clientport.AdmissionStanding {
			return &taskrepo.Standing{}
		},
	}
	if o, err := p.Owner(""); o != nil || !errors.Is(err, domain.ErrInvalid) {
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
	if route, err := owner.Select(foreign); route != nil || !errors.Is(err, domain.ErrIdentity) {
		t.Fatal("refused selection returned a handle", route, err)
	}
	route, err := owner.Select(ownerSelection())
	if err != nil {
		t.Fatal(err)
	}
	if original, ok := route.(*Route); !ok || original.Selection() != ownerSelection() {
		t.Fatal("original route lost", route)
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
	p := &Profile{
		Journal: j,
		NewStanding: func() clientport.AdmissionStanding {
			return &taskrepo.Standing{}
		},
	}
	if p.Unreadable() {
		t.Fatal("fresh journal unreadable")
	}
	m.damage([]byte("{"))
	_, _ = j.FindTask(filesystemCtx, "task")
	if !p.Unreadable() {
		t.Fatal("read failure not reported")
	}
}

func TestProfileListsAndReadsItsJournal(t *testing.T) {
	j, _ := filesystemFixture(t)
	filesystemLaunch(t, j, task.Codex)
	var profile capabilityport.ProfileJournal = &Profile{
		Journal: j,
		NewStanding: func() clientport.AdmissionStanding {
			return &taskrepo.Standing{}
		},
	}
	if rows, err := profile.List(filesystemCtx); err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	if op, err := profile.FindOperation(filesystemCtx, "create"); err != nil || op == nil || op.Intent.TaskID != "task" {
		t.Fatal(op, err)
	}
	if v, err := profile.FindTask(filesystemCtx, "task"); err != nil || v == nil || v.Task.ID() != "task" {
		t.Fatal(v, err)
	}
}
