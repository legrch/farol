package task

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestFilesystemLogicFinalAndParentACKSurviveLostACK(t *testing.T) {
	j, m := filesystemFixture(t)
	i, next := filesystemCreate(t, task.Codex)
	if _, err := j.AdmitTask(filesystemCtx, repoport.AdmitTaskParams{
		Intent:   i,
		Revision: 0,
		Prepared: next,
	}); err != nil {
		t.Fatal(err)
	}
	next = revised(t, next, func(v *task.Stored) {
		v.Run.Reference, v.Run.Lifecycle, v.Run.Result, v.Run.DispatchID, v.Admission.State = filesystemReference(task.Codex, "create"), task.Completed, "final", "create", task.AdmissionClosed
	})
	m.failAfter = true
	if err := j.FinishTask(filesystemCtx, repoport.FinishTaskParams{
		OperationID: "create",
		Receipt: task.Receipt{
			State:     task.Known,
			Reference: next.Reference(),
			Lifecycle: task.Completed,
			Result:    "final",
		},
		Task: next,
	}); !errors.Is(err, domain.ErrUnknown) {
		t.Fatal(err)
	}
	if op, err := j.FindOperation(filesystemCtx, "create"); err != nil || !op.Settled || op.Receipt.Result != "final" {
		t.Fatalf("retained final: %+v %v", op, err)
	}
	if snap, err := j.FindTask(filesystemCtx, "task"); err != nil || snap.Pending != "" || snap.Task.Result() != "final" {
		t.Fatalf("retained snapshot: %+v %v", snap, err)
	}
	reconnected, err := newFilesystem(m, "dev")
	if err != nil {
		t.Fatal(err)
	}
	if op, err := reconnected.FindOperation(filesystemCtx, "create"); err != nil || op.Receipt.Result != "final" {
		t.Fatal(err)
	}
	if err := reconnected.RecordObservation(filesystemCtx, repoport.RecordObservationParams{
		Snapshot: repoport.Snapshot{Task: next},
		Task:     next,
	}); !errors.Is(err, domain.ErrUnknown) {
		t.Fatal(err)
	}
	// Parent delivery is a separate intention and acknowledgement.
	j, m = filesystemFixture(t)
	filesystemLaunch(t, j, task.Codex)
	completed := filesystemComplete(t, j)
	before, _ := j.FindTask(filesystemCtx, "task")
	delivery := i
	delivery.OperationID, delivery.Action, delivery.Expected = "deliver", task.Deliver, completed.Reference()
	if _, err := j.AdmitTask(filesystemCtx, repoport.AdmitTaskParams{
		Intent:   delivery,
		Revision: before.Revision,
		Prepared: completed,
	}); err != nil {
		t.Fatal(err)
	}
	completed = revised(t, completed, func(v *task.Stored) { v.Run.DeliveryDispatchID = completed.DispatchID() })
	m.failAfter = true
	if err := j.FinishTask(filesystemCtx, repoport.FinishTaskParams{
		OperationID: "deliver",
		Receipt: task.Receipt{
			State:     task.Known,
			Reference: completed.Reference(),
		},
		Task: completed,
	}); !errors.Is(err, domain.ErrUnknown) {
		t.Fatal(err)
	}
	if op, err := j.FindOperation(filesystemCtx, "deliver"); err != nil || !op.Settled || op.Intent.Parent.ThreadID != "parent" || op.Receipt.State != task.Known {
		t.Fatalf("retained delivery: %+v %v", op, err)
	}
}
func TestFilesystemLogicFollowupRetainsOldResult(t *testing.T) {
	for _, p := range []task.Provider{task.Codex, task.Claude} {
		t.Run(string(p), func(t *testing.T) {
			j, _ := filesystemFixture(t)
			filesystemLaunch(t, j, p)
			old := filesystemComplete(t, j)
			before, _ := j.FindTask(filesystemCtx, "task")
			i, _ := filesystemCreate(t, p)
			i.OperationID, i.Expected, i.Admission.TaskEpoch, i.Admission.TurnID = "followup", old.Reference(), 2, "farol-followup"
			i.Action = task.Continue
			if p == task.Claude {
				i.Action = task.Resume
			}
			prepared := old
			prepared = revised(t, prepared, func(v *task.Stored) {
				v.Admission = task.ExecutionAdmission{
					Binding: i.Admission,
					State:   task.AdmissionActive,
				}
			})
			if _, err := j.AdmitTask(filesystemCtx, repoport.AdmitTaskParams{
				Intent:   i,
				Revision: before.Revision,
				Prepared: prepared,
			}); err != nil {
				t.Fatal(err)
			}
			pending, _ := j.FindTask(filesystemCtx, "task")
			if pending.Task.Reference() != old.Reference() || pending.Task.Result() != old.Result() || pending.Pending != "followup" {
				t.Fatal("old result lost before followup outcome")
			}
			ref := filesystemReference(p, "followup")
			if err := j.RecordProgress(filesystemCtx, repoport.RecordProgressParams{
				OperationID: "followup",
				Lineage:     ref,
			}); err != nil {
				t.Fatal(err)
			}
			prepared = revised(t, prepared, func(v *task.Stored) {
				v.Run.Reference, v.Run.Lifecycle, v.Run.DispatchID, v.Run.Result = ref, task.Running, "followup", ""
			})
			if err := j.FinishTask(filesystemCtx, repoport.FinishTaskParams{
				OperationID: "followup",
				Receipt: task.Receipt{
					State:     task.Known,
					Reference: ref,
					Lifecycle: task.Running,
				},
				Task: prepared,
			}); err != nil {
				t.Fatal(err)
			}
			retained, _ := j.FindOperation(filesystemCtx, "create")
			if retained.Receipt.Result != old.Result() || retained.Receipt.Lifecycle != task.Completed || retained.Receipt.Reference != old.Reference() {
				t.Fatalf("old dispatch: %+v", retained)
			}
			if err := j.RecordObservation(filesystemCtx, repoport.RecordObservationParams{
				Snapshot: *before,
				Task:     old,
			}); !errors.Is(err, domain.ErrConflict) {
				t.Fatal(err)
			}
		})
	}
}
func TestLaunchReferenceBelongsToOneRun(t *testing.T) {
	j, m := filesystemFixture(t)
	first := filesystemLaunch(t, j, task.Codex)
	filesystemComplete(t, j)
	for epoch, id := range []string{"second", "third"} {
		before, err := j.FindTask(filesystemCtx, "task")
		if err != nil {
			t.Fatal(err)
		}
		i, _ := filesystemCreate(t, task.Codex)
		i.OperationID, i.Action, i.Expected = id, task.Continue, before.Task.Reference()
		i.Admission.TaskEpoch, i.Admission.TurnID = uint64(epoch+2), "farol-"+id
		prepared := before.Task
		prepared = revised(t, prepared, func(v *task.Stored) {
			v.Admission = task.ExecutionAdmission{
				Binding: i.Admission,
				State:   task.AdmissionActive,
			}
		})
		if _, err := j.AdmitTask(filesystemCtx, repoport.AdmitTaskParams{
			Intent:   i,
			Revision: before.Revision,
			Prepared: prepared,
		}); err != nil {
			t.Fatal(err)
		}
		next := prepared
		next = revised(t, next, func(v *task.Stored) {
			v.Run = task.Run{
				Reference:  filesystemReference(task.Codex, id),
				DispatchID: id,
				Lifecycle:  task.Running,
			}
		})
		if id == "third" {
			pending := bytes.Clone(m.data)
			next = revised(t, next, func(v *task.Stored) { v.Run.Reference = first.Reference() })
			stale := task.Receipt{
				State:     task.Known,
				Reference: first.Reference(),
				Lifecycle: task.Running,
			}
			if err := j.RecordProgress(filesystemCtx, repoport.RecordProgressParams{
				OperationID: id,
				Lineage:     first.Reference(),
			}); !errors.Is(err, domain.ErrIdentity) {
				t.Fatal("stale progress", err)
			}
			if err := j.FinishTask(filesystemCtx, repoport.FinishTaskParams{
				OperationID: id,
				Receipt:     stale,
				Task:        next,
			}); !errors.Is(err, domain.ErrIdentity) {
				t.Fatal("stale settlement", err)
			}
			if !bytes.Equal(pending, m.data) {
				t.Fatal("changed the pending journal")
			}
			return
		}
		if err := j.RecordProgress(filesystemCtx, repoport.RecordProgressParams{
			OperationID: id,
			Lineage:     next.Reference(),
		}); err != nil {
			t.Fatal(err)
		}
		if err := j.FinishTask(filesystemCtx, repoport.FinishTaskParams{
			OperationID: id,
			Receipt: task.Receipt{
				State:     task.Known,
				Reference: next.Reference(),
				Lifecycle: task.Running,
			},
			Task: next,
		}); err != nil {
			t.Fatal(err)
		}
		filesystemComplete(t, j)
		// Captured before the ownership check for this ordinary two-run journal.
		if got := fmt.Sprintf("%x", sha256.Sum256(m.data)); got != "10cc87211ab66bcd203a7444d811700d38e8c94cffad4acd86f73b546dab7eb9" {
			t.Fatal("journal bytes changed", got)
		}
	}
}

func TestFilesystemLogicProgressRefusalKeepsPending(t *testing.T) {
	j, _ := filesystemFixture(t)
	i, next := filesystemCreate(t, task.Codex)
	_, _ = j.AdmitTask(filesystemCtx, repoport.AdmitTaskParams{
		Intent:   i,
		Revision: 0,
		Prepared: next,
	})
	if err := j.RecordProgress(filesystemCtx, repoport.RecordProgressParams{
		OperationID: "create",
		Lineage:     task.Reference{ThreadID: "thread"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := j.RecordProgress(filesystemCtx, repoport.RecordProgressParams{
		OperationID: "create",
		Lineage:     task.Reference{ThreadID: "foreign"},
	}); !errors.Is(err, domain.ErrIdentity) {
		t.Fatal(err)
	}
	for _, r := range []task.Receipt{{State: task.Uncertain}, {State: task.Rejected, Code: "TASK_PROVIDER_REFUSED"}} {
		if err := j.FinishTask(filesystemCtx, repoport.FinishTaskParams{
			OperationID: "create",
			Receipt:     r,
			Task:        next,
		}); !errors.Is(err, domain.ErrUnknown) {
			t.Fatal(err)
		}
	}
	snap, _ := j.FindTask(filesystemCtx, "task")
	op, _ := j.FindOperation(filesystemCtx, "create")
	if snap.Pending != "create" || op.Settled || op.Lineage.ThreadID != "thread" {
		t.Fatal("unknown fence released")
	}
}

// A thread alone runs nothing, so a create that Farol kept back after it is over.
// The stored refusal has the form it always had.
func TestFilesystemLogicACreateThatWasNotSentEndsWithItsThread(t *testing.T) {
	refused := task.Receipt{
		State: task.Rejected,
		Code:  task.NotSent,
	}
	for _, at := range []task.Reference{{}, {ThreadID: "thread"}, {ThreadID: "thread", TurnID: "turn"}} {
		j, m := filesystemFixture(t)
		i, next := filesystemCreate(t, task.Codex)
		if _, err := j.AdmitTask(filesystemCtx, repoport.AdmitTaskParams{
			Intent:   i,
			Revision: 0,
			Prepared: next,
		}); err != nil {
			t.Fatal(err)
		}
		if at != (task.Reference{}) {
			if err := j.RecordProgress(filesystemCtx, repoport.RecordProgressParams{
				OperationID: "create",
				Lineage:     at,
			}); err != nil {
				t.Fatal(err)
			}
		}
		next = revised(t, next, func(v *task.Stored) { v.Run.Lifecycle, v.Admission.State = task.Refused, task.AdmissionClosed })
		err := j.FinishTask(filesystemCtx, repoport.FinishTaskParams{
			OperationID: "create",
			Receipt:     refused,
			Task:        next,
		})
		if at.TurnID != "" {
			if !errors.Is(err, domain.ErrUnknown) {
				t.Fatal("a turn that started was refused", err)
			}
			continue
		}
		if err != nil {
			t.Fatal(at, err)
		}
		again, err := newFilesystem(m, "dev")
		if err != nil {
			t.Fatal(err)
		}
		op, err := again.FindOperation(filesystemCtx, "create")
		if err != nil || !op.Settled || op.Receipt != refused || op.Lineage != (task.Reference{}) {
			t.Fatal(at, op, err)
		}
	}
}

func TestFilesystemLogicDeliveryCannotRepeatOrOverwriteTerminal(t *testing.T) {
	j, _ := filesystemFixture(t)
	filesystemLaunch(t, j, task.Codex)
	terminal := filesystemComplete(t, j)
	before, _ := j.FindTask(filesystemCtx, "task")
	running := terminal
	running = revised(t, running, func(v *task.Stored) {
		v.Run.Lifecycle, v.Run.Result, v.Admission.State = task.Running, "", task.AdmissionActive
	})
	if err := j.RecordObservation(filesystemCtx, repoport.RecordObservationParams{
		Snapshot: *before,
		Task:     running,
	}); !errors.Is(err, domain.ErrState) {
		t.Fatal(err)
	}
	i, _ := filesystemCreate(t, task.Codex)
	i.OperationID, i.Action, i.Expected = "deliver", task.Deliver, terminal.Reference()
	if _, err := j.AdmitTask(filesystemCtx, repoport.AdmitTaskParams{
		Intent:   i,
		Revision: before.Revision,
		Prepared: terminal,
	}); err != nil {
		t.Fatal(err)
	}
	unknown, _ := j.FindTask(filesystemCtx, "task")
	if unknown.Pending != "deliver" || unknown.Task.DeliveryDispatchID() != "" {
		t.Fatal("completion fabricated parent acknowledgement")
	}
	terminal = revised(t, terminal, func(v *task.Stored) { v.Run.DeliveryDispatchID = terminal.DispatchID() })
	if err := j.FinishTask(filesystemCtx, repoport.FinishTaskParams{
		OperationID: "deliver",
		Receipt: task.Receipt{
			State: task.Rejected,
			Code:  "TASK_PARENT_REFUSED",
		},
		Task: terminal,
	}); err != nil {
		t.Fatal(err)
	}
	after, _ := j.FindTask(filesystemCtx, "task")
	i.OperationID = "different-delivery-key"
	if _, err := j.AdmitTask(filesystemCtx, repoport.AdmitTaskParams{
		Intent:   i,
		Revision: after.Revision,
		Prepared: terminal,
	}); !errors.Is(err, domain.ErrState) {
		t.Fatal(err)
	}
}
func TestFilesystemLogicCancellationAcknowledgesRequestOnly(t *testing.T) {
	j, _ := filesystemFixture(t)
	running := filesystemLaunch(t, j, task.Codex)
	before, _ := j.FindTask(filesystemCtx, "task")
	i, _ := filesystemCreate(t, task.Codex)
	i.OperationID, i.Action, i.Expected = "cancel", task.Cancel, running.Reference()
	running = revised(t, running, func(v *task.Stored) { v.Admission.State = task.AdmissionRevoked })
	if _, err := j.AdmitTask(filesystemCtx, repoport.AdmitTaskParams{
		Intent:   i,
		Revision: before.Revision,
		Prepared: running,
	}); err != nil {
		t.Fatal(err)
	}
	running = revised(t, running, func(v *task.Stored) { v.Run.CancelRequested = true })
	// A completion cannot put the active admission back over the revoked one.
	active := revised(t, running, func(v *task.Stored) { v.Admission.State = task.AdmissionActive })
	if err := j.FinishTask(filesystemCtx, repoport.FinishTaskParams{
		OperationID: "cancel",
		Receipt: task.Receipt{
			State:           task.Known,
			Reference:       running.Reference(),
			Lifecycle:       task.Running,
			CancelRequested: true,
		},
		Task: active,
	}); !errors.Is(err, domain.ErrIdentity) {
		t.Fatal(err)
	}
	if kept, err := j.FindTask(filesystemCtx, "task"); err != nil || kept.Pending != "cancel" || kept.Task.Reference() != before.Task.Reference() || kept.Task.Admission().State != task.AdmissionRevoked {
		t.Fatal("refused completion changed provider evidence", kept, err)
	}
	if err := j.FinishTask(filesystemCtx, repoport.FinishTaskParams{
		OperationID: "cancel",
		Receipt: task.Receipt{
			State:           task.Known,
			Reference:       running.Reference(),
			Lifecycle:       task.Running,
			CancelRequested: true,
		},
		Task: running,
	}); err != nil {
		t.Fatal(err)
	}
	after, _ := j.FindTask(filesystemCtx, "task")
	if after.Task.Lifecycle() != task.Running || !after.Task.CancelRequested() || after.Task.Admission().State != task.AdmissionRevoked {
		t.Fatal("cancel converted to terminal")
	}
}
