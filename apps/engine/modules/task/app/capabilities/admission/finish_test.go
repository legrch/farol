package admission

import (
	"errors"
	"strings"
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestProgressAndFinishNeedPendingOperation(t *testing.T) {
	_, m := filesystemFixture(t)
	_, r, i, next := reservationOwner(t, m)
	if err := r.RecordProgress(filesystemCtx, repoport.RecordProgressParams{
		OperationID: "missing",
		Lineage:     task.Reference{},
	}); !errors.Is(err, domain.ErrState) {
		t.Fatal(err)
	}
	ref := filesystemReference(task.Claude, i.OperationID)
	if err := r.RecordProgress(filesystemCtx, repoport.RecordProgressParams{
		OperationID: i.OperationID,
		Lineage:     ref,
	}); err != nil {
		t.Fatal(err)
	}
	next = revised(t, next, func(v *task.Stored) {
		v.Run.Reference, v.Run.Lifecycle, v.Run.DispatchID = ref, task.Running, i.OperationID
	})
	if err := r.FinishTask(filesystemCtx, repoport.FinishTaskParams{
		OperationID: i.OperationID,
		Receipt:     task.Receipt{State: task.Uncertain},
		Task:        next,
	}); !errors.Is(err, domain.ErrUnknown) {
		t.Fatal("unknown receipt finished", err)
	}
	reservationCurrent(t, r, false)
}

func TestFinishTerminalClosesAdmission(t *testing.T) {
	_, m := filesystemFixture(t)
	_, r, i, next := reservationOwner(t, m)
	ref := filesystemReference(task.Claude, i.OperationID)
	next = revised(t, next, func(v *task.Stored) {
		v.Run.Reference, v.Run.Lifecycle, v.Run.DispatchID = ref, task.Completed, i.OperationID
		v.Admission.State = task.AdmissionClosed
	})
	if err := r.FinishTask(filesystemCtx, repoport.FinishTaskParams{
		OperationID: i.OperationID,
		Receipt: task.Receipt{
			State:     task.Known,
			Reference: ref,
			Lifecycle: task.Completed,
		},
		Task: next,
	}); err != nil {
		t.Fatal(err)
	}
	reservationCurrent(t, r, false)
}

// The completion of a stop that still names the active admission is stored with
// the revoked one: its receipt is not lost and the turn does not open again.
func TestFinishKeepsTheAdmissionThatAStopRevoked(t *testing.T) {
	j, _ := filesystemFixture(t)
	_, route, _ := executionOwner(t, j, new(executionSink))
	before, err := route.FindTask(filesystemCtx, "task")
	if err != nil {
		t.Fatal(err)
	}
	stop := task.Intent{
		OperationID: "stop",
		TaskID:      "task",
		Action:      task.Cancel,
		Digest:      strings.Repeat("b", 64),
		Binding:     before.Task.Binding(),
		Parent:      before.Task.Parent(),
		Expected:    before.Task.Reference(),
		Admission:   before.Task.Admission().Binding,
	}
	prepared := revised(t, before.Task, func(v *task.Stored) { v.Admission.State = task.AdmissionRevoked })
	if admitted, err := route.AdmitTask(filesystemCtx, repoport.AdmitTaskParams{
		Intent:   stop,
		Revision: before.Revision,
		Prepared: prepared,
	}); err != nil || !admitted.Claimed {
		t.Fatal(admitted, err)
	}
	active := revised(t, before.Task, func(v *task.Stored) { v.Run.CancelRequested = true })
	receipt := task.Receipt{
		State:           task.Known,
		Reference:       active.Reference(),
		Lifecycle:       task.Running,
		CancelRequested: true,
	}
	if err := route.FinishTask(filesystemCtx, repoport.FinishTaskParams{
		OperationID: "stop",
		Receipt:     receipt,
		Task:        active,
	}); err != nil {
		t.Fatal(err)
	}
	after, err := route.FindTask(filesystemCtx, "task")
	if err != nil || after.Pending != "" || after.Task.Admission().State != task.AdmissionRevoked {
		t.Fatal(after, err)
	}
	reservationCurrent(t, route, false)
}
