package observation_test

import (
	"context"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/tests/support/handofffixture"
)

// one is a journal with one row that no create of these tests could store.
type one struct {
	capabilityport.ProfileJournal
	row repoport.Snapshot
}

func (o one) FindTask(context.Context, string) (*repoport.Snapshot, error) {
	return &o.row, nil
}

func TestATaskOfAChatIsNotShown(t *testing.T) {
	e := handofffixture.Start(t)
	granted, journal := e.Grant, e.Records.ProfileJournal
	for name, c := range map[string]struct {
		parent    task.Parent
		admission task.AdmissionBinding
		shown     bool
	}{
		"its own task": {task.Parent{}, task.AdmissionBinding{OwnerID: "owner"}, true},
		"a Chat task": {task.Parent{
			ThreadID: "chat",
			TurnID:   "turn",
		}, task.AdmissionBinding{OwnerID: "owner"}, false},
		"of no owner": {task.Parent{}, task.AdmissionBinding{}, false},
	} {
		var admission task.ExecutionAdmission
		if owner := c.admission.OwnerID; owner != "" {
			admission = admissionOf(owner, "task")
		}
		row := repoport.Snapshot{Task: restored(t, task.Stored{
			ID:        "task",
			Binding:   granted.Selection.Binding(),
			Parent:    c.parent,
			Admission: admission,
			Run:       task.Run{Lifecycle: task.Unknown},
		})}
		e.Records.ProfileJournal = one{journal, row}
		found, err := e.Observation.Find(context.Background(), capabilityport.FindParams{
			Grant:  &granted,
			TaskID: "task",
		})
		if c.shown && (found == nil || err != nil) || !c.shown && (found != nil || err != domain.ErrNotFound) {
			t.Fatal(name, found, err)
		}
	}
}

func restored(t *testing.T, s task.Stored) task.Task {
	t.Helper()
	v, err := task.Rehydrate(s)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// revised is the task with some of its parts stored differently.
func revised(t *testing.T, v task.Task, change func(*task.Stored)) task.Task {
	t.Helper()
	s := task.Stored{
		Admission: v.Admission(),
		ID:        v.ID(),
		Binding:   v.Binding(),
		Parent:    v.Parent(),
		Run:       v.Run(),
	}
	change(&s)
	return restored(t, s)
}

// admissionOf is a closed admission of the owner.
func admissionOf(ownerID, taskID string) task.ExecutionAdmission {
	return task.ExecutionAdmission{
		Binding: task.AdmissionBinding{
			OwnerID:       ownerID,
			SessionID:     "session",
			TaskID:        taskID,
			TaskEpoch:     1,
			ParticipantID: "participant",
			TurnID:        "farol-turn",
		},
		State: task.AdmissionClosed,
	}
}
