package admission

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestProgressAndFinishNeedPendingOperation(t *testing.T) {
	_, m := filesystemFixture(t)
	_, r, i, next := reservationOwner(t, m)
	if err := r.Progress(filesystemCtx, repo.ProgressParams{OperationID: "missing", Lineage: task.Reference{}}); !errors.Is(err, domain.ErrState) {
		t.Fatal(err)
	}
	ref := filesystemReference(task.Claude, i.OperationID)
	if err := r.Progress(filesystemCtx, repo.ProgressParams{OperationID: i.OperationID, Lineage: ref}); err != nil {
		t.Fatal(err)
	}
	next = revised(t, next, func(v *task.Stored) {
		v.Run.Reference, v.Run.Lifecycle, v.Run.DispatchID = ref, task.Running, i.OperationID
	})
	if err := r.Finish(filesystemCtx, repo.FinishParams{OperationID: i.OperationID, Receipt: task.Receipt{State: task.Uncertain}, Task: next}); !errors.Is(err, domain.ErrUnknown) {
		t.Fatal("unknown receipt finished", err)
	}
	reservationCurrent(t, r, false)
}

func TestFinishTerminalClosesAdmissionAndRevokeIsIdempotent(t *testing.T) {
	_, m := filesystemFixture(t)
	_, r, i, next := reservationOwner(t, m)
	ref := filesystemReference(task.Claude, i.OperationID)
	next = revised(t, next, func(v *task.Stored) {
		v.Run.Reference, v.Run.Lifecycle, v.Run.DispatchID = ref, task.Completed, i.OperationID
		v.Admission.State = task.AdmissionClosed
	})
	if err := r.Finish(filesystemCtx, repo.FinishParams{OperationID: i.OperationID, Receipt: task.Receipt{State: task.Known, Reference: ref, Lifecycle: task.Completed}, Task: next}); err != nil {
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
	if err != nil || snap.Task.Admission().State != task.AdmissionRevoked {
		t.Fatal(snap, err)
	}
}
