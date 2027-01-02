package observation_test

import (
	"context"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/tests/support/handofffixture"
)

func TestACreateOfAnotherOwnerIsNotRejected(t *testing.T) {
	e := handofffixture.Start(t)
	before := repoport.Snapshot{Pending: "operation"}
	before.Task = restored(t, task.Stored{
		Admission: admissionOf("another", "task"),
		ID:        "task",
		Binding:   e.Grant.Selection.Binding(),
		Run:       task.Run{Lifecycle: task.Unknown},
	})
	if err := e.Observation.Reject(context.Background(), before); err != domain.ErrNotFound {
		t.Fatal(err)
	}
	if e.Served.Claimed("operation") {
		t.Fatal("the operation was claimed")
	}
}

// leaving is a journal whose caller goes as the rejection of a create begins.
type leaving struct {
	capabilityport.ProfileJournal
	leave    context.CancelFunc
	rejected int
}

func (j *leaving) RejectUnstarted(ctx context.Context, before repoport.Snapshot) error {
	j.rejected++
	j.leave()
	if err := ctx.Err(); err != nil {
		return err
	}
	return j.ProfileJournal.RejectUnstarted(ctx, before)
}

// A look that ends cuts no write of the journal short, and begins none after it.
func TestARejectionThatBeganIsWrittenWhole(t *testing.T) {
	e := start(t)
	e.Codex.Lost = "start"
	out, err := e.call(handofffixture.Allowed).Create(t.Context(), creating("lost"))
	if err != nil || out.Receipt.State != task.Uncertain {
		t.Fatal(out, err)
	}
	stored, err := e.Store.FindTask(t.Context(), out.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	ctx, leave := context.WithCancel(t.Context())
	journal := &leaving{
		ProfileJournal: e.Records.ProfileJournal,
		leave:          leave,
	}
	e.Records.ProfileJournal = journal
	left, gone := context.WithCancel(t.Context())
	gone()
	if err := e.Observation.Reject(left, *stored); err != domain.ErrUnavailable || journal.rejected != 0 {
		t.Fatal("a caller that left began a write", err, journal.rejected)
	}
	if err := e.Observation.Reject(ctx, *stored); err != nil || journal.rejected != 1 {
		t.Fatal(err, journal.rejected)
	}
	if op, err := e.Store.FindOperation(t.Context(), "lost"); err != nil || !op.Settled || op.Receipt.Code != task.NotStarted {
		t.Fatal(op, err)
	}
}
