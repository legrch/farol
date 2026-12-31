package task

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestFilesystemLogicReplayAfterLostACKIsOnlyRetainedRead(t *testing.T) {
	j, m := filesystemFixture(t)
	i, next := filesystemCreate(task.Codex)
	m.failAfter = true
	_, _ = j.Admit(filesystemCtx, i, 0, next)
	a, err := j.Admit(filesystemCtx, i, 0, next)
	if err != nil || a.Claimed || a.Operation.Settled || a.Snapshot.Pending != "create" {
		t.Fatalf("read receipt: %+v %v", a, err)
	}
	if m.writes != 1 {
		t.Fatal("unknown publication retried")
	}
}
