//go:build darwin || linux

package fence

import (
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
)

func TestAReconcileRaisesBeforeItRemoves(t *testing.T) {
	s, repo, _ := fixture(t)
	if err := raise(s, "stale", "t"); err != nil {
		t.Fatal(err)
	}
	wanted := []domain.Operation{{ID: "1", Task: "t"}, {ID: "2", Task: "t"}}
	for writes, kind := range []failure.Kind{failure.Refused, failure.Unknown} {
		repo.write, repo.writes = errDisk, writes
		if _, err := s.Reconcile(ctx, ReconcileCommand{Unresolved: wanted}); failure.Of(err) != kind {
			t.Fatal(writes, err)
		}
		if _, entry := repo.Inspect(domain.Name("stale")); entry != domain.Raised {
			t.Fatal("removed before the raises", entry)
		}
	}
	repo.write = nil
	twice := append(wanted, domain.Operation{ID: "1", Task: "other"})
	if _, err := s.Reconcile(ctx, ReconcileCommand{Unresolved: twice}); err != nil {
		t.Fatal(err)
	}
	if record, _ := repo.Inspect(domain.Name("1")); record.Task != "other" {
		t.Fatal("the last naming of an operation does not count", record)
	}
	if _, entry := repo.Inspect(domain.Name("stale")); entry != domain.Gone {
		t.Fatal(entry)
	}
}
