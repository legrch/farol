package task

import (
	"errors"
	"testing"

	task "github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestStatusRefusesInvalidIdentifiers(t *testing.T) {
	s, _, _, p, _ := setup(task.Codex)
	if _, err := s.Status(ctx, StatusQuery{TaskID: ""}); !errors.Is(err, task.ErrInvalid) {
		t.Fatalf("status malformed id: %v", err)
	}
	if _, err := s.Status(ctx, StatusQuery{TaskID: "absent"}); !errors.Is(err, task.ErrNotFound) {
		t.Fatalf("status absent task: %v", err)
	}
	if p.calls != 0 || p.reads != 0 {
		t.Fatalf("refused reads reached the provider: calls=%d reads=%d", p.calls, p.reads)
	}
}

func TestStatusProjectsRetainedEvidence(t *testing.T) {
	s, _, _, _, _ := setup(task.Codex)
	create(t, s, task.Codex)
	status, err := s.Status(ctx, StatusQuery{TaskID: "task-1"})
	if err != nil || status.Task.ID != "task-1" || status.PendingOperationID != "" {
		t.Fatalf("unexpected status projection: %+v %v", status, err)
	}
}
