//go:build darwin || linux

package fence

import (
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
)

func TestAReconcileRaisesBeforeItRemoves(t *testing.T) {
	s, repo, _ := fixture(t)
	if err := raise(s, "stale", "t"); err != nil {
		t.Fatal(err)
	}
	wanted := []fence.Operation{{ID: "1", Task: "t"}, {ID: "2", Task: "t"}}
	for writes, kind := range []failure.Kind{failure.Refused, failure.Unknown} {
		repo.write, repo.writes = errDisk, writes
		if err := s.Reconcile(ctx, wanted); failure.Of(err) != kind {
			t.Fatal(writes, err)
		}
		if inspection := repo.InspectEntry(fence.Name("stale")); inspection.Entry != fence.Raised {
			t.Fatal("removed before the raises", inspection.Entry)
		}
	}
	repo.write = nil
	twice := append(wanted, fence.Operation{
		ID:   "1",
		Task: "other",
	})
	if err := s.Reconcile(ctx, twice); err != nil {
		t.Fatal(err)
	}
	if inspection := repo.InspectEntry(fence.Name("1")); inspection.Record.Task != "other" {
		t.Fatal("the last naming of an operation does not count", inspection.Record)
	}
	if inspection := repo.InspectEntry(fence.Name("stale")); inspection.Entry != fence.Gone {
		t.Fatal(inspection.Entry)
	}
}
