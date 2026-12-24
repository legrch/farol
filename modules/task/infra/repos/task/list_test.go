package task

import (
	"bytes"
	"errors"
	"testing"

	"github.com/legrch/farol/modules/task/domain/task"
)

func TestListNamesEveryTaskInOrderWithoutPublishing(t *testing.T) {
	j, m := filesystemFixture(t)
	if rows, err := j.List(filesystemCtx); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	running := filesystemLaunch(t, j, task.Codex)
	i, prepared := filesystemCreate(task.Codex)
	i.OperationID, i.TaskID, i.Admission.TaskID, i.Parent = "another", "a-task", "a-task", task.Parent{}
	prepared.ID, prepared.Admission.Binding, prepared.Parent = i.TaskID, i.Admission, i.Parent
	if _, err := j.Admit(filesystemCtx, i, 0, prepared); err != nil {
		t.Fatal(err)
	}
	stored, writes := bytes.Clone(m.data), m.writes
	rows, err := j.List(filesystemCtx)
	if err != nil || len(rows) != 2 {
		t.Fatal(rows, err)
	}
	if first := rows[0]; first.Snapshot.Task != prepared || first.Snapshot.Pending != "another" || first.Pending != task.Create {
		t.Fatal("pending task", first)
	}
	if second := rows[1]; second.Snapshot.Task != running || second.Pending != "" {
		t.Fatal("running task", second)
	}
	if m.writes != writes || !bytes.Equal(m.data, stored) {
		t.Fatal("a list changed the stored image")
	}
}

func TestListOfAnUnreadableJournalIsUnknown(t *testing.T) {
	j, m := filesystemFixture(t)
	m.unreadable = true
	if rows, err := j.List(filesystemCtx); rows != nil || !errors.Is(err, task.ErrUnknown) {
		t.Fatal(rows, err)
	}
}
