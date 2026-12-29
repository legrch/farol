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

// The handle of an earlier turn neither polls the turn that followed it nor
// tells its state, whether that one runs or has ended.
func TestStatusOfAnEarlierTurnIsRefused(t *testing.T) {
	_, j, a, f, d := setup(task.Codex)
	o, old := ownerRoute(t, j)
	earlier := ownedService(t, old, a, f, d)
	create(t, earlier, task.Codex)
	complete(t, earlier)
	r, err := o.Select(selection(2, "followup-turn"))
	if err != nil {
		t.Fatal(err)
	}
	later := ownedService(t, r, a, f, d)
	f.receipt.Reference = reference(task.Codex, "turn-2")
	if _, err := later.Control(ctx, ControlCommand{"follow-up", "task-1", "follow up", task.Continue}); err != nil {
		t.Fatal(err)
	}
	refused := func(when string) {
		t.Helper()
		reads := f.reads
		if _, err := earlier.Status(ctx, StatusQuery{TaskID: "task-1"}); !errors.Is(err, task.ErrIdentity) || f.reads != reads {
			t.Fatalf("%s: %v, %d polls", when, err, f.reads-reads)
		}
	}
	refused("running")
	f.observation.Reference = f.receipt.Reference
	if out, err := later.Status(ctx, StatusQuery{TaskID: "task-1"}); err != nil || out.Task.Lifecycle != task.Completed {
		t.Fatal(out, err)
	}
	refused("ended")
}
