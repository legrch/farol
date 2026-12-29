package task

import (
	"errors"
	"testing"

	task "github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestOperationRefusesInvalidIdentifiers(t *testing.T) {
	s, _, _, p, _ := setup(task.Codex)
	if _, err := s.Operation(ctx, OperationQuery{OperationID: ""}); !errors.Is(err, task.ErrInvalid) {
		t.Fatalf("operation malformed id: %v", err)
	}
	if _, err := s.Operation(ctx, OperationQuery{OperationID: "absent"}); !errors.Is(err, task.ErrNotFound) {
		t.Fatalf("operation absent: %v", err)
	}
	if p.calls != 0 || p.reads != 0 {
		t.Fatalf("refused reads reached the provider: calls=%d reads=%d", p.calls, p.reads)
	}
}

func TestOperationProjectsRetainedEvidence(t *testing.T) {
	s, _, _, _, _ := setup(task.Codex)
	create(t, s, task.Codex)
	op, err := s.Operation(ctx, OperationQuery{OperationID: "create-1"})
	if err != nil || op.OperationID != "create-1" || op.TaskID != "task-1" || op.Action != task.Create {
		t.Fatalf("unexpected operation projection: %+v %v", op, err)
	}
}
