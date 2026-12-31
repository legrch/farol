package observation_test

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/tests/support/handofffixture"
)

// one is a journal with one row that no create of these tests could store.
type one struct {
	capability.ProfileJournal
	row repo.Snapshot
}

func (o one) Read(context.Context, string) (*repo.Snapshot, error) { return &o.row, nil }

func TestATaskOfAChatIsNotShown(t *testing.T) {
	e := handofffixture.Start(t)
	granted, journal := e.Grant, e.Records.ProfileJournal
	for name, c := range map[string]struct {
		parent    task.Parent
		admission task.AdmissionBinding
		shown     bool
	}{
		"its own task": {task.Parent{}, task.AdmissionBinding{OwnerID: "owner"}, true},
		"a Chat task":  {task.Parent{ThreadID: "chat", TurnID: "turn"}, task.AdmissionBinding{OwnerID: "owner"}, false},
		"of no owner":  {task.Parent{}, task.AdmissionBinding{}, false},
	} {
		row := repo.Snapshot{Task: task.Task{ID: "task", Binding: granted.Selection.Binding(), Parent: c.parent, Admission: task.ExecutionAdmission{Binding: c.admission}}}
		e.Records.ProfileJournal = one{journal, row}
		found, err := e.Observation.Find(context.Background(), &granted, "task")
		if c.shown && (found == nil || err != nil) || !c.shown && (found != nil || err != domain.ErrNotFound) {
			t.Fatal(name, found, err)
		}
	}
}
