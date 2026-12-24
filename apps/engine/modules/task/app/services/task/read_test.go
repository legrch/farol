package task

import (
	"errors"
	"testing"

	task "github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestReadRefusesMalformedAndUnknownIdentifiers(t *testing.T) {
	s, _, _, p, _ := setup(task.Codex)
	if _, err := s.Status(ctx, StatusQuery{TaskID: ""}); !errors.Is(err, task.ErrInvalid) {
		t.Fatalf("status malformed id: %v", err)
	}
	if _, err := s.Result(ctx, ResultQuery{TaskID: ""}); !errors.Is(err, task.ErrInvalid) {
		t.Fatalf("result malformed id: %v", err)
	}
	if _, err := s.Operation(ctx, OperationQuery{OperationID: ""}); !errors.Is(err, task.ErrInvalid) {
		t.Fatalf("operation malformed id: %v", err)
	}
	if _, err := s.Status(ctx, StatusQuery{TaskID: "absent"}); !errors.Is(err, task.ErrNotFound) {
		t.Fatalf("status absent task: %v", err)
	}
	if _, err := s.Operation(ctx, OperationQuery{OperationID: "absent"}); !errors.Is(err, task.ErrNotFound) {
		t.Fatalf("operation absent: %v", err)
	}
	if p.calls != 0 || p.reads != 0 {
		t.Fatalf("refused reads reached the provider: calls=%d reads=%d", p.calls, p.reads)
	}
}

func TestReadResultProjectsRetainedTerminalEvidence(t *testing.T) {
	s, _, _, _, _ := setup(task.Codex)
	create(t, s, task.Codex)
	out, err := s.Result(ctx, ResultQuery{TaskID: "task-1"})
	if err != nil {
		t.Fatal(err)
	}
	if out.TaskID != "task-1" || out.DispatchID != "create-1" || out.Lifecycle != task.Completed || out.Text != "final" || !out.Retained {
		t.Fatalf("unexpected result projection: %+v", out)
	}
	status, err := s.Status(ctx, StatusQuery{TaskID: "task-1"})
	if err != nil || status.Task.ID != "task-1" || status.PendingOperationID != "" {
		t.Fatalf("unexpected status projection: %+v %v", status, err)
	}
	op, err := s.Operation(ctx, OperationQuery{OperationID: "create-1"})
	if err != nil || op.OperationID != "create-1" || op.TaskID != "task-1" || op.Action != task.Create {
		t.Fatalf("unexpected operation projection: %+v %v", op, err)
	}
}
