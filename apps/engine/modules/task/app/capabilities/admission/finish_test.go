package admission

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestProgressAndFinishNeedPendingOperation(t *testing.T) {
	_, m := filesystemFixture(t)
	_, r, i, next := reservationOwner(t, m)
	if err := r.Progress(filesystemCtx, "missing", task.Reference{}); !errors.Is(err, domain.ErrState) {
		t.Fatal(err)
	}
	ref := filesystemReference(task.Claude, i.OperationID)
	if err := r.Progress(filesystemCtx, i.OperationID, ref); err != nil {
		t.Fatal(err)
	}
	next.Reference, next.Lifecycle, next.DispatchID = ref, task.Running, i.OperationID
	if err := r.Finish(filesystemCtx, i.OperationID, task.Receipt{State: task.Uncertain}, next); !errors.Is(err, domain.ErrUnknown) {
		t.Fatal("unknown receipt finished", err)
	}
	reservationCurrent(t, r, false)
}

func TestFinishTerminalClosesAdmissionAndRevokeIsIdempotent(t *testing.T) {
	_, m := filesystemFixture(t)
	_, r, i, next := reservationOwner(t, m)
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
