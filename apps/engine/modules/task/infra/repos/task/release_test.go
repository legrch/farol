package task

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestReleaseComparesTheImageAndPreservesTheOperation(t *testing.T) {
	j, m := filesystemFixture(t)
	i, row := filesystemCreate(task.Codex)
	i.Parent, row.Parent = task.Parent{}, task.Parent{}
	if _, err := j.Admit(t.Context(), i, 0, row); err != nil {
		t.Fatal(err)
	}
	if err := j.Progress(t.Context(), i.OperationID, task.Reference{ThreadID: "thread"}); err != nil {
		t.Fatal(err)
	}
	rows, err := j.List(t.Context())
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	target := rows[0].Release
	stale := target
	stale.Revision--
	count := m.writes
	if _, err := j.Release(t.Context(), "owner", stale, 111); err != task.ErrConflict {
		t.Fatal(err)
	}
	if _, err := j.Release(t.Context(), "other", target, 111); err != task.ErrNotFound || count != m.writes {
		t.Fatal(err)
	}
	for _, at := range []uint64{123, 456} {
		if got, err := j.Release(t.Context(), "owner", target, at); err != nil || got != 123 || m.writes != count+1 {
			t.Fatal(got, err, m.writes)
		}
	}
	op, err := j.Lookup(t.Context(), i.OperationID)
	if err != nil || op.Settled || op.Lineage.ThreadID != "thread" || op.Receipt.State != task.Uncertain {
		t.Fatal(op, err)
	}
}

func TestAReleaseWhoseWriteIsUnknownFencesTheJournal(t *testing.T) {
	j, m := filesystemFixture(t)
	i, row := filesystemCreate(task.Codex)
	i.Parent, row.Parent = task.Parent{}, task.Parent{}
	if _, err := j.Admit(t.Context(), i, 0, row); err != nil {
		t.Fatal(err)
	}
	if err := j.Progress(t.Context(), i.OperationID, task.Reference{ThreadID: "thread"}); err != nil {
		t.Fatal(err)
	}
	rows, err := j.List(t.Context())
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	m.failAfter = true
	writes := m.writes
	if at, err := j.Release(t.Context(), "owner", rows[0].Release, 123); at != 0 || err != task.ErrUnknown || !j.Fenced() || m.writes != writes+1 {
		t.Fatal(at, err)
	}
	if _, err := j.List(t.Context()); err != task.ErrUnknown {
		t.Fatal(err)
	}
}
