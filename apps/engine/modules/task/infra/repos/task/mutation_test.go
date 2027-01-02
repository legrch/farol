package task

import (
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestAdmitRefusesForgedPreparation(t *testing.T) {
	j, _ := filesystemFixture(t)
	running := filesystemLaunch(t, j, task.Codex)
	before, err := j.FindTask(filesystemCtx, running.ID())
	if err != nil {
		t.Fatal(err)
	}
	i, _ := filesystemCreate(t, task.Codex)
	i.OperationID, i.Action, i.Expected = "message", task.Message, running.Reference()
	forged := revised(t, running, func(s *task.Stored) { s.Run.Result = "forged" })
	if _, err := j.AdmitTask(filesystemCtx, repoport.AdmitTaskParams{
		Intent:   i,
		Revision: before.Revision,
		Prepared: forged,
	}); err != domain.ErrIdentity {
		t.Fatal(err)
	}
}

func TestFinishRefusesForgedTask(t *testing.T) {
	j, _ := filesystemFixture(t)
	i, prepared := filesystemCreate(t, task.Codex)
	if _, err := j.AdmitTask(filesystemCtx, repoport.AdmitTaskParams{
		Intent:   i,
		Prepared: prepared,
	}); err != nil {
		t.Fatal(err)
	}
	r := task.Receipt{
		State:     task.Known,
		Reference: filesystemReference(task.Codex, i.OperationID),
		Lifecycle: task.Running,
	}
	forged := revised(t, prepared, func(s *task.Stored) {
		s.Run = task.Run{
			DispatchID: i.OperationID,
			Reference:  r.Reference,
			Lifecycle:  r.Lifecycle,
			Result:     "forged",
		}
	})
	if err := j.FinishTask(filesystemCtx, repoport.FinishTaskParams{
		OperationID: i.OperationID,
		Receipt:     r,
		Task:        forged,
	}); err != domain.ErrIdentity {
		t.Fatal(err)
	}
}
