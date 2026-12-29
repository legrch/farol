package mutation

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestConnectorObservationPreflightAndFinalAuthorityRevocation(t *testing.T) {
	for _, stage := range []int{1, 2} {
		t.Run(map[int]string{1: "preflight", 2: "final"}[stage], func(t *testing.T) {
			f := newConnectorFixture(t)
			f.store.record = connectorCompletedRecord(t, f)
			guard := f.current(t)
			guard.hook = func(call int, inspect func() error) error {
				if call == stage {
					return authority.Fail("AUTHORITY_PATH_DENIED", "computer-policy")
				}
				return inspect()
			}
			observer, err := NewConnectorObserver(f.selection.ConnectorOwner, f.store, guard)
			if err != nil {
				t.Fatal(err)
			}
			out, err := observer.Observe(context.Background(), ConnectorObservation{"work", "note.md"})
			if out != nil {
				t.Fatal("revoked read disclosed metadata")
			}
			requireCode(t, err, "AUTHORITY_PATH_DENIED")
			if guard.calls != stage || f.store.loads != stage-1 || f.store.admissions != 0 || f.store.saves != 0 || f.native.calls != 0 || f.lease.calls != 0 {
				t.Fatal("revoked read did IO/effects at wrong stage")
			}
		})
	}
}
