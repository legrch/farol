package task

import (
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestFilesystemLogicReplayAfterLostACKIsOnlyRetainedRead(t *testing.T) {
	j, m := filesystemFixture(t)
	i, next := filesystemCreate(t, task.Codex)
	m.failAfter = true
	_, _ = j.AdmitTask(filesystemCtx, repoport.AdmitTaskParams{
		Intent:   i,
		Revision: 0,
		Prepared: next,
	})
	a, err := j.AdmitTask(filesystemCtx, repoport.AdmitTaskParams{
		Intent:   i,
		Revision: 0,
		Prepared: next,
	})
	if err != nil || a.Claimed || a.Operation.Settled || a.Snapshot.Pending != "create" {
		t.Fatalf("read receipt: %+v %v", a, err)
	}
	if m.writes != 1 {
		t.Fatal("unknown publication retried")
	}
}
