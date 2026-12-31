package access

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
)

// Every phase an interrupted Stop can be left in. It restricts its own lifetime
// whatever is claimed, and a later one until a fresh start has proven it over.
// Releasing writes nothing, acknowledges nothing and permits nothing again.
func TestStopOfAnEarlierLifetimeBindsNoProvenFreshStart(t *testing.T) {
	for _, phase := range []journal.StopPhase{
		journal.StopAdmissionIntent, journal.StopEffectIntent, journal.StopAcknowledged, journal.StoppedSettingsIntent,
		journal.StoppedSettingsAcknowledged, journal.StopCleanupIntent, journal.StopCleanupAcknowledged, journal.StopUnresolved,
	} {
		t.Run(string(phase), func(t *testing.T) {
			ctx := context.Background()
			f := fixtureState(t)
			approve(t, f)
			r := stopAt(t, f, 1, phase)
			if held, err := f.store.SettleInheritedStop(ctx, true); err != nil || !held {
				t.Fatal("a lifetime released its own Stop", held, err)
			}
			store := restored(t, f)
			ledger := filepath.Join(f.root, stopLedgerName)
			before, err := os.ReadFile(ledger)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := store.Status(ctx); err == nil {
				t.Fatal("a later lifetime passed an unproven Stop")
			}
			if held, err := store.SettleInheritedStop(ctx, false); err != nil || !held {
				t.Fatal("released without a proof", held, err)
			}
			if held, err := store.SettleInheritedStop(ctx, true); err != nil || held {
				t.Fatal("a proven fresh start stayed bound", held, err)
			}
			if _, err := store.Status(ctx); err != nil {
				t.Fatal(err)
			}
			if after, err := os.ReadFile(ledger); err != nil || !bytes.Equal(before, after) {
				t.Fatal("releasing wrote the ledger", err)
			}
			entry, err := store.ObserveOriginalStop(ctx, r.OperationID)
			if err != nil || entry.Phase != phase {
				t.Fatal("the entry changed", entry.Phase, err)
			}
			if _, err := entry.Certificate(); err == nil {
				t.Fatal("a released Stop became a certificate")
			}
			if err := refuseStop(ctx, store, r.OperationID); err == nil {
				t.Fatal("a released Stop was classified afresh")
			}
			if _, first, err := store.BeginStop(ctx, r); err != nil || first {
				t.Fatal("a released Stop was admitted again", err)
			}
			// A successor binds as any Stop does and takes the released one's
			// place, in the write that admits it.
			f.store = store
			second := admittedStop(t, f, 2)
			status, err := store.StopStatus(ctx)
			if err != nil || !status.Restricted || len(status.Ledger.Entries) != 1 || status.Ledger.Entries[0].Request != second {
				t.Fatal("successor", status, err)
			}
			if _, err := store.Status(ctx); err == nil {
				t.Fatal("the successor restricts nothing")
			}
			// The next lifetime reads it alone.
			next := restored(t, f)
			if held, err := next.SettleInheritedStop(ctx, true); err != nil || held {
				t.Fatal(held, err)
			}
		})
	}
}
