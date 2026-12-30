package task

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestAdmitRefusesForeignTaskAndReplayIsOnlyARead(t *testing.T) {
	j, m := filesystemFixture(t)
	_, r, i, next := reservationOwner(t, j)
	writes := m.writes
	out, err := r.Admit(filesystemCtx, i, 0, next)
	if err != nil || out == nil || out.Claimed || m.writes != writes {
		t.Fatalf("replay wrote or claimed: %+v %v", out, err)
	}
	changed := i
	changed.Digest = "b" + i.Digest[1:]
	if _, err := r.Admit(filesystemCtx, changed, 0, next); !errors.Is(err, task.ErrConflict) {
		t.Fatal(err)
	}
	foreign := i
	foreign.TaskID = "other"
	if _, err := r.Admit(filesystemCtx, foreign, 0, next); !errors.Is(err, task.ErrIdentity) {
		t.Fatal(err)
	}
}

func TestProgressAndFinishNeedPendingOperation(t *testing.T) {
	j, _ := filesystemFixture(t)
	_, r, i, next := reservationOwner(t, j)
	if err := r.Progress(filesystemCtx, "missing", task.Reference{}); !errors.Is(err, task.ErrState) {
		t.Fatal(err)
	}
	ref := filesystemReference(task.Claude, i.OperationID)
	if err := r.Progress(filesystemCtx, i.OperationID, ref); err != nil {
		t.Fatal(err)
	}
	next.Reference, next.Lifecycle, next.DispatchID = ref, task.Running, i.OperationID
	if err := r.Finish(filesystemCtx, i.OperationID, task.Receipt{State: task.Uncertain}, next); !errors.Is(err, task.ErrUnknown) {
		t.Fatal("unknown receipt finished", err)
	}
	reservationCurrent(t, r, false)
}

func TestFinishTerminalClosesAdmissionAndRevokeIsIdempotent(t *testing.T) {
	j, _ := filesystemFixture(t)
	_, r, i, next := reservationOwner(t, j)
	ref := filesystemReference(task.Claude, i.OperationID)
	next.Reference, next.Lifecycle, next.DispatchID = ref, task.Completed, i.OperationID
	next.Admission.State = task.AdmissionClosed
	if err := r.Finish(filesystemCtx, i.OperationID, task.Receipt{State: task.Known, Reference: ref, Lifecycle: task.Completed}, next); err != nil {
		t.Fatal(err)
	}
	reservationCurrent(t, r, false)
	if err := r.Revoke(filesystemCtx); err != nil {
		t.Fatal(err)
	}
	if err := r.Revoke(filesystemCtx); err != nil {
		t.Fatal("second revoke", err)
	}
	snap, err := r.Read(filesystemCtx, "task")
	if err != nil || snap.Task.Admission.State != task.AdmissionRevoked {
		t.Fatal(snap, err)
	}
}

func TestRevokeWithoutTaskIsNotFound(t *testing.T) {
	j, _ := filesystemFixture(t)
	o, _ := New(j, "task")
	r, _ := o.Select(ownerSelection())
	if err := r.Revoke(filesystemCtx); !errors.Is(err, task.ErrNotFound) {
		t.Fatal(err)
	}
}

// A launch whose route closed while its intention was being written never
// reaches the provider: the write stays, the outcome is unknown.
func TestAdmitWithholdsALaunchWhoseRouteClosedDuringItsWrite(t *testing.T) {
	j, m := filesystemFixture(t)
	o, _ := New(j, "task")
	r, _ := o.Select(ownerSelection())
	i, next := filesystemCreate(task.Codex)
	m.publishing = r.Fence
	if out, err := r.Admit(filesystemCtx, i, 0, next); out != nil || !errors.Is(err, task.ErrUnknown) {
		t.Fatal("launch admitted over a closed route", out, err)
	}
	if op, err := j.Lookup(filesystemCtx, i.OperationID); err != nil || op == nil || op.Settled {
		t.Fatal("pending intention", op, err)
	}
	reservationCurrent(t, r, false)
}

// busyJournal refuses the next launch for its folder. meanwhile runs inside that.
type busyJournal struct {
	repo.AdmissionJournal
	busy      bool
	meanwhile func()
}

func (j *busyJournal) Admit(ctx context.Context, i task.Intent, revision uint64, prepared task.Task) (*repo.Admission, error) {
	if !j.busy {
		return j.AdmissionJournal.Admit(ctx, i, revision, prepared)
	}
	if j.meanwhile != nil {
		j.meanwhile()
	}
	return nil, task.ErrBusy
}

// A launch refused for its folder was not stored, so the same turn may launch once the
// folder is free, unless it was fenced meanwhile. Until then it has no admission.
func TestALaunchRefusedForItsFolderSpendsNoEpoch(t *testing.T) {
	for name, fenced := range map[string]bool{"refused": false, "fenced meanwhile": true} {
		t.Run(name, func(t *testing.T) {
			j, m := filesystemFixture(t)
			store := &busyJournal{AdmissionJournal: j, busy: true}
			o, _ := New(store, "task")
			r, _ := o.Select(ownerSelection())
			if fenced {
				store.meanwhile = r.Fence
			}
			i, next := filesystemCreate(task.Codex)
			if out, err := r.Admit(filesystemCtx, i, 0, next); out != nil || !errors.Is(err, task.ErrBusy) || m.writes != 0 {
				t.Fatal(out, err)
			}
			reservationCurrent(t, r, false)
			if r.Sendable(task.Create) == nil {
				t.Fatal("a launch that was not stored may be sent")
			}
			store.busy = false
			out, err := r.Admit(filesystemCtx, i, 0, next)
			if (err == nil && out.Claimed) == fenced {
				t.Fatal("the next launch", out, err)
			}
			reservationCurrent(t, r, !fenced)
		})
	}
}

// The next turn of a task is refused for its folder and asked again: the same turn is
// taken, and until then the one before it stands.
func TestAContinueRefusedForItsFolderCanBeAskedAgain(t *testing.T) {
	j, _ := filesystemFixture(t)
	launched := filesystemLaunch(t, j, task.Codex)
	prepared := filesystemComplete(t, j)
	store := &busyJournal{AdmissionJournal: j, busy: true}
	o, _ := New(store, launched.ID)
	scope := ownerSelection()
	scope.TaskEpoch, scope.TurnID = 2, "next-turn"
	r, err := o.Select(scope)
	if err != nil {
		t.Fatal(err)
	}
	before, err := r.Read(filesystemCtx, launched.ID)
	if err != nil {
		t.Fatal(err)
	}
	i, _ := filesystemCreate(task.Codex)
	i.OperationID, i.Action, i.Expected = "next", task.Continue, launched.Reference
	i.Admission.TaskEpoch, i.Admission.TurnID = 2, "next-turn"
	prepared.Admission = task.ExecutionAdmission{Binding: i.Admission, State: task.AdmissionActive}
	for range 2 {
		if out, err := r.Admit(filesystemCtx, i, before.Revision, prepared); out != nil || !errors.Is(err, task.ErrBusy) {
			t.Fatal(out, err)
		}
		reservationCurrent(t, r, false)
		if o.binding != launched.Admission.Binding {
			t.Fatal("the turn before was given up", o.binding)
		}
	}
	store.busy = false
	if out, err := r.Admit(filesystemCtx, i, before.Revision, prepared); err != nil || !out.Claimed {
		t.Fatal("refused for good", out, err)
	}
	reservationCurrent(t, r, true)
}

// A turn whose admission ended while an operation on it was pending stays closed
// through that operation's progress: its own end follows the reply, is recorded
// before Finish, and a route left unavailable would refuse it.
func TestProgressKeepsAnEndedAdmissionClosed(t *testing.T) {
	for name, action := range map[string]task.Action{"stop": task.Cancel, "revoked message": task.Message} {
		t.Run(name, func(t *testing.T) {
			j, _ := filesystemFixture(t)
			_, route, _ := executionOwner(t, j, new(executionSink))
			before, err := route.Read(filesystemCtx, "task")
			if err != nil {
				t.Fatal(err)
			}
			pending := task.Intent{OperationID: "pending", TaskID: "task", Action: action, Digest: strings.Repeat("b", 64), Binding: before.Task.Binding, Parent: before.Task.Parent, Expected: before.Task.Reference, Admission: before.Task.Admission.Binding}
			prepared := before.Task
			if action == task.Cancel {
				prepared.Admission.State = task.AdmissionRevoked
			}
			if admitted, err := route.Admit(filesystemCtx, pending, before.Revision, prepared); err != nil || !admitted.Claimed {
				t.Fatal(admitted, err)
			}
			if action == task.Message {
				if err := route.Revoke(filesystemCtx); err != nil {
					t.Fatal(err)
				}
			}
			if err := route.Progress(filesystemCtx, "pending", before.Task.Reference); err != nil {
				t.Fatal(err)
			}
			if err := route.WithCurrent(filesystemCtx, func(current *task.CurrentBinding) error {
				if current != nil {
					t.Error("progress reissued the ended admission")
				}
				return nil
			}); err != nil {
				t.Fatal("route left unavailable", err)
			}
			end := retainedEvent(before.Task, 1)
			end.Kind, end.ReportedLifecycle, end.ItemID = task.ProviderTerminal, task.Interrupted, ""
			if err := route.RecordEvent(filesystemCtx, end); err != nil {
				t.Fatal("end of the turn refused", err)
			}
			op, err := j.Lookup(filesystemCtx, "create")
			if err != nil || len(op.Events.Events) != 1 {
				t.Fatal("end of the turn lost", op, err)
			}
		})
	}
}

// fullJournal has no room for a message. meanwhile runs inside that refusal.
type fullJournal struct {
	repo.AdmissionJournal
	meanwhile func()
	refusal   error
}

func (j *fullJournal) Admit(ctx context.Context, i task.Intent, revision uint64, prepared task.Task) (*repo.Admission, error) {
	if i.Action != task.Message || j.refusal == nil {
		return j.AdmissionJournal.Admit(ctx, i, revision, prepared)
	}
	if j.meanwhile != nil {
		j.meanwhile()
	}
	return nil, j.refusal
}

// A message the journal has no room for costs the turn nothing. A fence that came
// meanwhile stands, and any other refusal closes the route as before.
func TestAMessageRefusedAsFullLeavesTheRouteAsItWas(t *testing.T) {
	for name, tc := range map[string]struct {
		refusal error
		fenced  bool
		current bool
	}{
		"full":                  {task.ErrFull, false, true},
		"full and fenced since": {task.ErrFull, true, false},
		"another refusal":       {task.ErrUnavailable, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			j, _ := filesystemFixture(t)
			full := &fullJournal{AdmissionJournal: j}
			_, route, _ := executionOwner(t, full, new(executionSink))
			reservationCurrent(t, route, true)
			before, err := route.Read(filesystemCtx, "task")
			if err != nil {
				t.Fatal(err)
			}
			message := task.Intent{OperationID: "message", TaskID: "task", Action: task.Message, Digest: strings.Repeat("b", 64), Binding: before.Task.Binding, Parent: before.Task.Parent, Expected: before.Task.Reference, Admission: before.Task.Admission.Binding}
			full.refusal = tc.refusal
			if tc.fenced {
				full.meanwhile = route.Fence
			}
			if out, err := route.Admit(filesystemCtx, message, before.Revision, before.Task); out != nil || !errors.Is(err, tc.refusal) {
				t.Fatal(out, err)
			}
			reservationCurrent(t, route, tc.current)
			if (route.Sendable(task.Message) == nil) != tc.current {
				t.Fatal("sendable", route.Sendable(task.Message))
			}
			// Once there is room again the running turn takes a message.
			full.refusal = nil
			out, err := route.Admit(filesystemCtx, message, before.Revision, before.Task)
			if (err == nil && out.Claimed) != tc.current {
				t.Fatal("the next message", out, err)
			}
		})
	}
}
