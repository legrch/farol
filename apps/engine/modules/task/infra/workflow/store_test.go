//go:build darwin || linux

package workflow

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	taskrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/task"
)

func TestHeldIsTheSameFilesystemByIdentityOnly(t *testing.T) {
	f := runtimeNewFixture(t, 1, "task")
	journal := &taskrepo.Profile{Journal: f.store}
	first, ok := Held(journal)
	again, _ := Held(journal)
	if !ok || first != again || first != repo.WorkflowStore(Store{f.store}) {
		t.Fatal("the same filesystem held twice differs", ok)
	}
	other := runtimeNewFixture(t, 1, "task")
	journal.Journal = other.store
	if replaced, ok := Held(journal); !ok || replaced == first {
		t.Fatal("another filesystem held as the captured one", ok)
	}
	var absent *taskrepo.Filesystem
	for _, refused := range []repo.AdmissionJournal{nil, absent, otherJournal{}} {
		journal.Journal = refused
		if held, ok := Held(journal); ok || held != nil {
			t.Fatal("journal without global admission held", held)
		}
	}
	if _, err := first.Plan(runtimeCtx, "absent"); err != task.ErrNotFound {
		t.Fatal(err)
	}
	if op, err := first.Lookup(runtimeCtx, "absent"); op != nil || err != nil {
		t.Fatal(op, err)
	}
	plan := runtimePlan("workflow", "task")
	if _, err := f.store.SaveWorkflow(runtimeCtx, plan, 1); err != nil {
		t.Fatal(err)
	}
	if got, err := first.Plan(runtimeCtx, "workflow"); err != nil || got.ID != "workflow" || len(got.Steps) != 1 {
		t.Fatal(got, err)
	}
}

// otherJournal admits without being the Task filesystem.
type otherJournal struct{ repo.AdmissionJournal }
