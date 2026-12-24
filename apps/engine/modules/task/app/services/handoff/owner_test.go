package handoff

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// ownerWay is the engine's way for its owner: the granted selection under both
// rights, whatever the connector is granted.
type ownerWay struct {
	e     *engine
	gone  bool
	asked int
}

func (w *ownerWay) Owner(_ context.Context, binding task.Binding) (*capability.HandoffGrant, error) {
	w.asked++
	grant := w.e.grant
	if w.gone || binding != grant.Selection.Binding() {
		return nil, task.ErrUnavailable
	}
	grant.See, grant.Control, grant.Authority = true, true, approval{w.e, grant.Selection}
	return &grant, nil
}

// switchedOff takes everything from the connector: no right and no route.
func (e *engine) switchedOff() *engine {
	e.grant.See, e.grant.Control, e.published = false, false, task.ErrUnavailable
	return e
}

func (e *engine) owner(ways capability.HandoffOwners) *Owner {
	e.t.Helper()
	o, err := NewOwner(e.d, ways)
	if err != nil {
		e.t.Fatal(err)
	}
	return o
}

func pressing(taskID, operation string) OwnerStop {
	return OwnerStop{OperationID: operation, TaskID: taskID, DispatchID: "op"}
}

func TestTheOwnerStopsATurnWithTheConnectorSwitchedOff(t *testing.T) {
	for _, restarted := range []bool{false, true} {
		e := start(t)
		id := e.created("op")
		if restarted {
			e = e.restart()
		}
		o := e.switchedOff().owner(&ownerWay{e: e})
		if _, err := e.Stop(context.Background(), stopping(id, "op", "theirs")); !errors.Is(err, task.ErrUnavailable) {
			t.Fatal("the connector was not switched off", err)
		}
		for range 2 {
			out, err := o.Stop(context.Background(), pressing(id, "stop"))
			if err != nil || !out.Requested || out.Ended || !out.Receipt.CancelRequested || e.codex.sent() != 2 {
				t.Fatal(restarted, out, err)
			}
		}
		if _, err := o.Stop(context.Background(), OwnerStop{OperationID: "other", TaskID: id, DispatchID: "stale"}); !errors.Is(err, ErrDispatch) || e.codex.sent() != 2 {
			t.Fatal("stale dispatch", err)
		}
		e.codex.end("op", task.Interrupted, "")
		if out, err := o.Stop(context.Background(), pressing(id, "stop")); err != nil || !out.Ended || e.codex.sent() != 2 {
			t.Fatal(out, err)
		}
	}
}

func TestAnOwnersStopWithoutAWayStoresNothing(t *testing.T) {
	e := start(t)
	id := e.created("op")
	o := e.switchedOff().owner(&ownerWay{e: e, gone: true})
	stored := e.bytes()
	out, err := o.Stop(context.Background(), pressing(id, "stop"))
	if out != nil || !errors.Is(err, task.ErrUnavailable) || errors.Is(err, task.ErrUnknown) || e.codex.sent() != 1 || !bytes.Equal(stored, e.bytes()) {
		t.Fatal(out, err)
	}
}

// A stop that is stored may have been sent: without a way it is not told as
// refused, and it is never sent again.
func TestAnOwnersStoredStopIsNeverToldAsRefusedNorSentAgain(t *testing.T) {
	e := start(t)
	id := e.created("op")
	way := &ownerWay{e: e}
	o := e.owner(way)
	e.codex.lost = "turn"
	out, err := o.Stop(context.Background(), pressing(id, "stop"))
	if err != nil || out.Receipt.State != task.Uncertain || out.Ended || e.codex.sent() != 2 {
		t.Fatal(out, err)
	}
	e.codex.lost = ""
	if out, err := o.Stop(context.Background(), pressing(id, "stop")); err != nil || out.Receipt.State != task.Uncertain || e.codex.sent() != 2 {
		t.Fatal("asked twice", out, err)
	}
	way.gone = true
	if out, err := o.Stop(context.Background(), pressing(id, "stop")); out != nil || !errors.Is(err, task.ErrUnknown) || e.codex.sent() != 2 {
		t.Fatal(out, err)
	}
}

func TestAnOwnersStopKeepsTheProofsOfTheService(t *testing.T) {
	e := start(t)
	id := e.created("op")
	o := e.owner(&ownerWay{e: e})
	for name, c := range map[string]struct {
		command OwnerStop
		want    error
	}{
		"no operation":    {OwnerStop{TaskID: id, DispatchID: "op"}, task.ErrInvalid},
		"no such task":    {pressing("t-000000000000000000000000", "stop"), task.ErrNotFound},
		"another's press": {pressing(id, "op"), task.ErrConflict},
	} {
		if out, err := o.Stop(context.Background(), c.command); out != nil || !errors.Is(err, c.want) || e.codex.sent() != 1 {
			t.Fatal(name, out, err)
		}
	}
	e.grant.Capabilities.Cancel = false
	if out, err := o.Stop(context.Background(), pressing(id, "stop")); out != nil || !errors.Is(err, task.ErrUnsupported) || e.codex.sent() != 1 {
		t.Fatal("a stop without the proof of an interrupt", out, err)
	}
}

func TestTheOwnerSeesTheirTasksWhateverIsGranted(t *testing.T) {
	e := start(t)
	id := e.created("op")
	way := &ownerWay{e: e}
	o := e.switchedOff().owner(way)
	rows, err := o.List(context.Background())
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	if r := rows[0]; r.TaskID != id || r.DispatchID != "op" || r.Lifecycle != task.Running || r.Folder != "/fixture/project" || r.StartedAt != 1 || r.SeenAt != 1 || !r.CanStop {
		t.Fatal(r)
	}
	// No way, no stop, but the row stays.
	way.gone = true
	if rows, err := o.List(context.Background()); err != nil || len(rows) != 1 || rows[0].CanStop {
		t.Fatal(rows, err)
	}
	// Nor without the proof of an interrupt, or once a stop was asked.
	way.gone, e.grant.Capabilities.Cancel = false, false
	if rows, err := o.List(context.Background()); err != nil || rows[0].CanStop {
		t.Fatal(rows, err)
	}
	e.grant.Capabilities.Cancel = true
	if _, err := o.Stop(context.Background(), pressing(id, "stop")); err != nil {
		t.Fatal(err)
	}
	if rows, err := o.List(context.Background()); err != nil || !rows[0].CancelRequested || rows[0].CanStop {
		t.Fatal(rows, err)
	}
}

// A turn that ended by itself while nobody looked still reads as running: the
// report of Codex is told beside that, and no stop is offered.
func TestATurnCodexReportedAsEndedIsNotOfferedAStop(t *testing.T) {
	e := start(t)
	id := e.created("op")
	if err := e.codex.report("op", task.ExecutionEvent{EventID: "end", Kind: task.ProviderTerminal, ReportedLifecycle: task.Completed}); err != nil {
		t.Fatal(err)
	}
	way := &ownerWay{e: e}
	o := e.switchedOff().owner(way)
	rows, err := o.List(context.Background())
	if err != nil || len(rows) != 1 || rows[0].TaskID != id || rows[0].Lifecycle != task.Running || rows[0].Reported != task.Completed || rows[0].CanStop || way.asked != 0 {
		t.Fatal(rows, err, way.asked)
	}
}

type listed struct {
	repo.ProfileJournal
	rows []repo.ProfileTask
}

func (l listed) List(context.Context) ([]repo.ProfileTask, error) { return l.rows, nil }

func TestTheOwnersListPutsWorkFirstThenTheLastHeardOf(t *testing.T) {
	e := start(t)
	stored := func(n int, lifecycle task.Lifecycle, seen uint64) repo.ProfileTask {
		var found repo.ProfileTask
		found.Seen = seen
		found.Snapshot.Task = task.Task{ID: fmt.Sprintf("t-%024d", n), Lifecycle: lifecycle, Binding: e.grant.Selection.Binding()}
		found.Snapshot.Task.Admission.Binding.OwnerID = "owner"
		return found
	}
	rows := []repo.ProfileTask{stored(1, task.Completed, 0), stored(2, task.Completed, 10), stored(3, task.Running, 5),
		stored(4, task.Failed, 20), stored(5, task.Unknown, 0), stored(6, task.Completed, 0)}
	other, chat := stored(7, task.Running, 99), stored(8, task.Running, 99)
	other.Snapshot.Task.Admission.Binding.OwnerID = "another"
	chat.Snapshot.Task.Parent = task.Parent{ThreadID: "thread", TurnID: "turn"}
	ended := stored(9, task.Running, 15)
	ended.Reported = task.Completed
	// A report ends only the running turn it was made of: not a turn about to
	// start, though a message to the ended one may still be pending.
	reported := func(n int, lifecycle task.Lifecycle, seen uint64, pending task.Action) repo.ProfileTask {
		found := stored(n, lifecycle, seen)
		found.Reported, found.Pending, found.Snapshot.Pending = task.Completed, pending, "next"
		return found
	}
	rows = append(rows, other, chat, ended, reported(10, task.Completed, 1, task.Continue),
		reported(11, task.Running, 2, task.Resume), reported(12, task.Running, 16, task.Message))
	for n := range maxRows {
		rows = append(rows, stored(100+n, task.Completed, 1))
	}
	d := e.d
	d.Journal = listed{rows: rows}
	o, err := NewOwner(d, &ownerWay{e: e})
	if err != nil {
		t.Fatal(err)
	}
	got, err := o.List(context.Background())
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
