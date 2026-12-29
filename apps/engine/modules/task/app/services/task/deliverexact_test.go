package task

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	task "github.com/legrch/farol/apps/engine/modules/task/domain/task"
	providerclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/provider"
	"github.com/legrch/farol/apps/engine/modules/task/infra/intent"
)

func TestExactDeliverySnapshotCASRejectsFreshOwnerSuccessor(t *testing.T) {
	_, j, a, p, d := setup(task.Codex)
	owner, old := ownerRoute(t, j)
	winner := ownedService(t, old, a, p, d)
	create(t, winner, task.Codex)
	complete(t, winner)
	barrier := &deliveryAdmissionBarrier{SelectedJournal: old, entered: make(chan struct{}), release: make(chan struct{})}
	loser, err := NewOwned(barrier, a, map[task.Provider]client.Provider{task.Codex: p}, d, intent.Fingerprint, providerclient.NewProgress)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := loser.DeliverExact(ctx, DeliverExactCommand{"old-delivery", "task-1", "create-1", reference(task.Codex, "turn-1")})
		done <- err
	}()
	await(t, barrier.entered)
	fresh, err := owner.Select(selection(2, "successor-turn"))
	if err != nil {
		t.Fatal(err)
	}
	p.receipt.Reference = reference(task.Codex, "turn-2")
	if _, err := ownedService(t, fresh, a, p, d).ContinueExact(ctx, ContinueExactCommand{"successor", "task-1", "next", "create-1"}); err != nil {
		t.Fatal(err)
	}
	before, _ := j.Read(ctx, "task-1")
	close(barrier.release)
	if err := awaitError(t, done); !errors.Is(err, task.ErrUnknown) {
		t.Fatal("old owner mutated successor", err)
	}
	after, _ := j.Read(ctx, "task-1")
	op, _ := j.Lookup(ctx, "old-delivery")
	if *after != *before || op != nil || d.calls != 0 || p.calls != 2 {
		t.Fatal("stale delivery reached parent", after, op)
	}
}
