package task

import (
	"errors"
	"testing"

	task "github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestLateMetadataChecksAuthorityWithoutChangingTerminalResult(t *testing.T) {
	s, j, a, _, _ := setup(task.Codex)
	create(t, s, task.Codex)
	s.Status(ctx, StatusQuery{"task-1"})
	op := j.ops["create-1"]
	e := task.ExecutionEvent{RunID: "task-1", DispatchID: "create-1", EventID: "late", StreamID: "stream", Generation: 1, SourceSequence: 1, TimestampMillis: 100, Kind: task.ToolStarted, Source: task.RuntimeEvidence, Reference: op.Receipt.Reference, ItemID: "item"}
	if _, err := s.RecordExecution(ctx, RecordExecutionCommand{Event: e}); err != nil {
		t.Fatal(err)
	}
	if len(j.ops["create-1"].Events.Events) != 0 || j.ops["create-1"].Receipt != op.Receipt {
		t.Fatal("late event changed terminal evidence")
	}
	a.denied = true
	if _, err := s.RecordExecution(ctx, RecordExecutionCommand{Event: e}); err == nil {
		t.Fatal("late event bypassed revoked authority")
	}
}

func TestRecordExecutionRefusesMalformedEventsBeforeAnyJournalRead(t *testing.T) {
	s, _, _, _, _ := setup(task.Codex)
	out, err := s.RecordExecution(ctx, RecordExecutionCommand{Event: task.ExecutionEvent{}})
	if out != nil || !errors.Is(err, task.ErrInvalid) {
		t.Fatalf("empty event accepted: %+v %v", out, err)
	}
}
