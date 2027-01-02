package task

import (
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func retainedEvent(t task.Task, n uint64) task.ExecutionEvent {
	return task.ExecutionEvent{
		RunID:           t.ID(),
		DispatchID:      t.DispatchID(),
		EventID:         "event",
		StreamID:        "stream",
		Generation:      1,
		SourceSequence:  n,
		TimestampMillis: 100,
		Kind:            task.ToolStarted,
		Source:          task.RuntimeEvidence,
		Reference:       t.Reference(),
		ItemID:          "item",
	}
}
func TestFilesystemExecutionMetadataRestartsWithoutTouchingAdmissionOrReceipts(t *testing.T) {
	j, m := filesystemFixture(t)
	next := filesystemLaunch(t, j, task.Codex)
	before, _ := j.FindTask(filesystemCtx, next.ID())
	if err := j.RecordEvent(filesystemCtx, retainedEvent(next, 1)); err != nil {
		t.Fatal(err)
	}
	after, _ := j.FindTask(filesystemCtx, next.ID())
	if *after != *before {
		t.Fatal("metadata changed task/admission")
	}
	again, err := newFilesystem(m, "dev")
	if err != nil {
		t.Fatal(err)
	}
	op, _ := again.FindOperation(filesystemCtx, next.DispatchID())
	if len(op.Events.Events) != 1 || op.Receipt.Lifecycle != task.Running {
		t.Fatal(op)
	}
	originalWrites := m.writes
	if err := again.RecordEvent(filesystemCtx, retainedEvent(next, 1)); err != nil || m.writes != originalWrites {
		t.Fatal("duplicate republished", err)
	}
	terminal := filesystemComplete(t, again)
	if err := again.RecordEvent(filesystemCtx, retainedEvent(terminal, 2)); !errors.Is(err, domain.ErrState) {
		t.Fatal("late metadata reopened terminal", err)
	}
	if strings.Contains(string(m.data), "PRIVATE_TRANSCRIPT") {
		t.Fatal("transcript retained")
	}
}
func TestFilesystemEventPublicationUnknownKeepsExistingEffectFence(t *testing.T) {
	j, m := filesystemFixture(t)
	next := filesystemLaunch(t, j, task.Codex)
	m.failAfter = true
	if err := j.RecordEvent(filesystemCtx, retainedEvent(next, 1)); !errors.Is(err, domain.ErrUnknown) {
		t.Fatal(err)
	}
	if err := j.RecordEvent(filesystemCtx, retainedEvent(next, 2)); !errors.Is(err, domain.ErrUnknown) {
		t.Fatal("unknown retried", err)
	}
	op, err := j.FindOperation(filesystemCtx, next.DispatchID())
	if err != nil || len(op.Events.Events) != 1 {
		t.Fatal("published metadata lost", op, err)
	}
}
