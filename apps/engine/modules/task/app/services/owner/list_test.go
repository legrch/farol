package owner

import (
	"context"
	"fmt"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/tests/support/handofffixture"
)

func TestTheOwnerSeesTheirTasksWhateverIsGranted(t *testing.T) {
	e := start(t)
	id := e.created("op")
	way := &handofffixture.OwnerWay{E: e.Engine}
	o := e.switchedOff().owner(way)
	rows, err := rowsOf(context.Background(), o)
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	if r := rows[0]; r.TaskID != id || r.DispatchID != "op" || r.Lifecycle != task.Running || r.Folder != "/fixture/project" || r.StartedAt != 1 || r.SeenAt != 1 || !r.CanStop {
		t.Fatal(r)
	}
	// No way, no stop, but the row stays.
	way.Gone = true
	if rows, err := rowsOf(context.Background(), o); err != nil || len(rows) != 1 || rows[0].CanStop {
		t.Fatal(rows, err)
	}
	// Nor without the proof of an interrupt, or once a stop was asked.
	way.Gone, e.Grant.Capabilities.Cancel = false, false
	if rows, err := rowsOf(context.Background(), o); err != nil || rows[0].CanStop {
		t.Fatal(rows, err)
	}
	e.Grant.Capabilities.Cancel = true
	if _, err := o.StopHandoff(context.Background(), pressing(id, "stop")); err != nil {
		t.Fatal(err)
	}
	if rows, err := rowsOf(context.Background(), o); err != nil || !rows[0].CancelRequested || rows[0].CanStop {
		t.Fatal(rows, err)
	}
}

// A turn that ended by itself while nobody looked still reads as running: the
// report of Codex is told beside that, and no stop is offered.
func TestATurnCodexReportedAsEndedIsNotOfferedAStop(t *testing.T) {
	e := start(t)
	id := e.created("op")
	if err := e.Codex.Report("op", task.ExecutionEvent{
		EventID:           "end",
		Kind:              task.ProviderTerminal,
		ReportedLifecycle: task.Completed,
	}); err != nil {
		t.Fatal(err)
	}
	way := &handofffixture.OwnerWay{E: e.Engine}
	o := e.switchedOff().owner(way)
	rows, err := rowsOf(context.Background(), o)
	if err != nil || len(rows) != 1 || rows[0].TaskID != id || rows[0].Lifecycle != task.Running || rows[0].Reported != task.Completed || rows[0].CanStop || way.Asked != 0 {
		t.Fatal(rows, err, way.Asked)
	}
}

// After a restart nothing is remembered. The list says that Farol will try where
// Codex can be looked for, and looks for none.
func TestTheListOffersStopAfterARestartWithoutLookingForCodex(t *testing.T) {
	e := start(t)
	e.created("op")
	e = e.restart()
	way := &handofffixture.OwnerWay{
		E:         e.Engine,
		Gone:      true,
		Reachable: true,
	}
	o := e.switchedOff().owner(way)
	rows, err := rowsOf(context.Background(), o)
	if err != nil || len(rows) != 1 || !rows[0].CanStop || way.Sought != 0 {
		t.Fatal(rows, err, way.Sought)
	}
	way.Reachable = false
	if rows, err := rowsOf(context.Background(), o); err != nil || rows[0].CanStop {
		t.Fatal(rows, err)
	}
	// A turn whose end was reported takes no stop, wherever Codex could be found.
	e = start(t)
	e.created("op")
	if err := e.Codex.Report("op", task.ExecutionEvent{
		EventID:           "end",
		Kind:              task.ProviderTerminal,
		ReportedLifecycle: task.Completed,
	}); err != nil {
		t.Fatal(err)
	}
	e = e.restart()
	rows, err = rowsOf(context.Background(), e.switchedOff().owner(&handofffixture.OwnerWay{
		E:         e.Engine,
		Gone:      true,
		Reachable: true,
	}))
	if err != nil || len(rows) != 1 || rows[0].CanStop {
		t.Fatal(rows, err)
	}
}

type listed struct {
	capabilityport.ProfileJournal
	rows []repoport.ProfileTask
}

func (l listed) List(context.Context) ([]repoport.ProfileTask, error) { return l.rows, nil }

func TestTheOwnersListPutsWorkFirstThenTheLastHeardOf(t *testing.T) {
	e := start(t)
	stored := func(n int, lifecycle task.Lifecycle, seen uint64) repoport.ProfileTask {
		var found repoport.ProfileTask
		found.Seen = seen
		id := fmt.Sprintf("t-%024d", n)
		run := task.Run{Lifecycle: lifecycle}
		if lifecycle != task.Unknown {
			run.DispatchID, run.Reference = "dispatch", task.Reference{
				ThreadID: "thread",
				TurnID:   "turn",
			}
		}
		found.Snapshot.Task = restored(t, task.Stored{
			Admission: owners(id),
			ID:        id,
			Binding:   e.Grant.Selection.Binding(),
			Run:       run,
		})
		return found
	}
	rows := []repoport.ProfileTask{stored(1, task.Completed, 0), stored(2, task.Completed, 10), stored(3, task.Running, 5),
		stored(4, task.Failed, 20), stored(5, task.Unknown, 0), stored(6, task.Completed, 0)}
	other, chat := stored(7, task.Running, 99), stored(8, task.Running, 99)
	other.Snapshot.Task = revised(t, other.Snapshot.Task, func(v *task.Stored) { v.Admission.Binding.OwnerID = "another" })
	chat.Snapshot.Task = revised(t, chat.Snapshot.Task, func(v *task.Stored) {
		v.Parent = task.Parent{
			ThreadID: "thread",
			TurnID:   "turn",
		}
	})
	ended := stored(9, task.Running, 15)
	ended.Reported = task.Completed
	// A report ends only the running turn it was made of: not a turn about to
	// start, though a message to the ended one may still be pending.
	reported := func(n int, lifecycle task.Lifecycle, seen uint64, pending task.Action) repoport.ProfileTask {
		found := stored(n, lifecycle, seen)
		found.Reported, found.Pending, found.Snapshot.Pending = task.Completed, pending, "next"
		return found
	}
	rows = append(rows, other, chat, ended, reported(10, task.Completed, 1, task.Continue),
		reported(11, task.Running, 2, task.Resume), reported(12, task.Running, 16, task.Message))
	for n := range maxRows {
		rows = append(rows, stored(100+n, task.Completed, 1))
	}
	parts := e.parts
	parts.Journal = listed{rows: rows}
	o := serving(e, &parts, &handofffixture.OwnerWay{E: e.Engine})
	got, err := rowsOf(context.Background(), o)
	if err != nil || len(got) != maxRows {
		t.Fatal(len(got), err)
	}
	for place, n := range []int{3, 11, 10, 5, 4, 12, 9, 2, 100} {
		if want := fmt.Sprintf("t-%024d", n); got[place].TaskID != want {
			t.Fatal(place, got[place].TaskID, want)
		}
	}
	for place, want := range []task.Lifecycle{"", "", "", "", "", task.Completed, task.Completed} {
		if got[place].Reported != want {
			t.Fatal(place, got[place].TaskID, got[place].Reported)
		}
	}
}
