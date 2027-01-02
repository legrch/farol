package turn

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestLateMetadataChecksAuthorityWithoutChangingTerminalResult(t *testing.T) {
	s, j, a, _ := setup(task.Codex)
	create(t, s, task.Codex)
	_, _ = observed(s)
	op := j.ops["create-1"]
	e := task.ExecutionEvent{
		RunID:           "task-1",
		DispatchID:      "create-1",
		EventID:         "late",
		StreamID:        "stream",
		Generation:      1,
		SourceSequence:  1,
		TimestampMillis: 100,
		Kind:            task.ToolStarted,
		Source:          task.RuntimeEvidence,
		Reference:       op.Receipt.Reference,
		ItemID:          "item",
	}
	if err := s.recordExecution(ctx, e); err != nil {
		t.Fatal(err)
	}
	if len(j.ops["create-1"].Events.Events) != 0 || j.ops["create-1"].Receipt != op.Receipt {
		t.Fatal("late event changed terminal evidence")
	}
	a.denied = true
	if err := s.recordExecution(ctx, e); err == nil {
		t.Fatal("late event bypassed revoked authority")
	}
}

func TestRecordExecutionRefusesMalformedEventsBeforeAnyJournalRead(t *testing.T) {
	s, _, _, _ := setup(task.Codex)
	err := s.recordExecution(ctx, task.ExecutionEvent{})
	if !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("empty event accepted: %v", err)
	}
}
