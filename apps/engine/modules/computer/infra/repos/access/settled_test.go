package access

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
)

// Each successor of a released entry takes its place: deaths fill no ledger.
func TestStopReleasedEntriesDoNotFillTheLedger(t *testing.T) {
	f := fixtureState(t)
	ctx := context.Background()
	for n := 1; n <= journal.MaxStopEntries+2; n++ {
		admittedStop(t, f, n)
		f.store = restored(t, f)
		if held, err := f.store.SettleInheritedStop(ctx, true); err != nil || held {
			t.Fatal(n, held, err)
		}
	}
	s, err := f.store.StopStatus(ctx)
	if err != nil || s.Restricted || len(s.Ledger.Entries) != 1 || s.Ledger.Entries[0].Request != stopStoreRequest(f, journal.MaxStopEntries+2) {
		t.Fatal(err, len(s.Ledger.Entries))
	}
}
