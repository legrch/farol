package observation_test

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/tests/support/handofffixture"
)

func TestACreateOfAnotherOwnerIsNotRejected(t *testing.T) {
	e := handofffixture.Start(t)
	before := repo.Snapshot{Pending: "operation"}
	before.Task.Admission.Binding.OwnerID = "another"
	if err := e.Observation.Reject(context.Background(), before); err != task.ErrNotFound {
		t.Fatal(err)
	}
	if e.Served.Claimed("operation") {
		t.Fatal("the operation was claimed")
	}
}
