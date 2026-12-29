package task

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	task "github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestExactCancelSnapshotCASRejectsCompletionAndSuccessor(t *testing.T) {
	winner, j, a, p, d := setup(task.Codex)
	create(t, winner, task.Codex)
	blocked := &exactParentBarrierProvider{fakeProvider: &fakeProvider{caps: p.caps, receipt: p.receipt}, entered: make(chan struct{}), release: make(chan struct{})}
	loser := newService(j, a, map[task.Provider]client.Provider{task.Codex: blocked}, d)
	done := make(chan error, 1)
	go func() {
		_, err := loser.CancelExact(ctx, CancelExactCommand{"old-cancel", "task-1", "create-1", reference(task.Codex, "turn-1"), ""})
		done <- err
	}()
	await(t, blocked.entered)
	complete(t, winner)
	p.receipt.Reference = reference(task.Codex, "turn-2")
	if _, err := winner.ContinueExact(ctx, ContinueExactCommand{"successor", "task-1", "next", "create-1"}); err != nil {
		t.Fatal(err)
	}
	before, _ := j.Read(ctx, "task-1")
	close(blocked.release)
	if err := awaitError(t, done); !errors.Is(err, task.ErrUnknown) {
		t.Fatal("old snapshot was admitted", err)
	}
	after, _ := j.Read(ctx, "task-1")
	op, _ := j.Lookup(ctx, "old-cancel")
	if *after != *before || op != nil || blocked.calls != 0 || p.calls != 2 {
		t.Fatal("CAS substituted successor", after, op)
	}
}
