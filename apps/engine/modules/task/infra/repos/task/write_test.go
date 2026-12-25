package task

import (
	"errors"
	"strings"
	"testing"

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

// A turn whose admission ended while an operation on it was pending stays closed
// through that operation's progress: its own end follows the reply, is recorded
// before Finish, and a route left unavailable would refuse it.
func TestProgressKeepsAnEndedAdmissionClosed(t *testing.T) {
	for name, action := range map[string]task.Action{"stop": task.Cancel, "revoked message": task.Message} {
		t.Run(name, func(t *testing.T) {
			j, _ := filesystemFixture(t)
			_, route, _ := executionOwner(t, j)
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
