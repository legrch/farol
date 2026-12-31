package admission

import (
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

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
			pending := task.Intent{OperationID: "pending", TaskID: "task", Action: action, Digest: strings.Repeat("b", 64), Binding: before.Task.Binding(), Parent: before.Task.Parent(), Expected: before.Task.Reference(), Admission: before.Task.Admission().Binding}
			prepared := before.Task
			if action == task.Cancel {
				prepared = revised(t, prepared, func(v *task.Stored) { v.Admission.State = task.AdmissionRevoked })
			}
			if admitted, err := route.Admit(filesystemCtx, repo.AdmitParams{Intent: pending, Revision: before.Revision, Prepared: prepared}); err != nil || !admitted.Claimed {
				t.Fatal(admitted, err)
			}
			if action == task.Message {
				if err := route.Revoke(filesystemCtx); err != nil {
					t.Fatal(err)
				}
			}
			if err := route.Progress(filesystemCtx, repo.ProgressParams{OperationID: "pending", Lineage: before.Task.Reference()}); err != nil {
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
