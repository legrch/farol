//go:build darwin || linux

package access

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	stop "github.com/legrch/farol/modules/computer/domain/journal"
)

// stopAt admits original Stop n and records it up to phase, with the receipts
// each phase holds. No native or Settings effect is asserted by it.
func stopAt(t *testing.T, f stateFixture, n int, phase stop.StopPhase) stop.StopRequest {
	t.Helper()
	ctx := context.Background()
	r := admittedStop(t, f, n)
	if phase == stop.StopRefusedBeforeDispatch {
		if err := f.store.RefuseStopBeforeDispatch(ctx, r.OperationID); err != nil {
			t.Fatal(err)
		}
		return r
	}
	e, _ := f.store.stops.Find(r.OperationID)
	last := phase
	if phase == stop.StopUnresolved {
		last = stop.StopEffectIntent
	}
	next := strings.Repeat("f", 64)
	steps := []func(){
		func() { e.Phase = stop.StopEffectIntent },
		func() {
			e.Phase = stop.StopAcknowledged
			e.Closure = &stop.StopClosure{EffectID: r.StopEffectID, BackendGeneration: r.BackendGeneration, RuntimeID: r.RuntimeID,
				LifecycleID: r.BootUUID, StopRevision: "1", PreparationRevision: "0", ClosureOperationID: r.BootUUID, ClosureDigest: next}
		},
		func() {
			e.Phase = stop.StoppedSettingsIntent
			e.SettingsIntent = &stop.StopSettingsPlan{EffectID: r.SettingsEffectID, ExpectedRevision: r.ExpectedRevision, ExpectedDigest: r.SettingsDigest,
				NextRevision: "2", NextDigest: next, ComputerGeneration: r.ComputerGeneration, ConnectorGeneration: r.ConnectorGeneration, ConsentDigest: r.ConsentDigest}
		},
		func() {
			e.Phase = stop.StoppedSettingsAcknowledged
			e.SettingsAck = &stop.StopSettingsReceipt{EffectID: r.SettingsEffectID, Revision: "2", DocumentDigest: next,
				ComputerGeneration: r.ComputerGeneration, ConnectorGeneration: r.ConnectorGeneration, ConsentDigest: r.ConsentDigest}
		},
		func() { e.Phase = stop.StopCleanupIntent },
		func() {
			e.Phase = stop.StopCleanupAcknowledged
			e.CleanupAck = &stop.StopCleanupReceipt{EffectID: r.CleanupEffectID, BackendGeneration: r.BackendGeneration, RuntimeID: r.RuntimeID, Digest: next}
		},
		func() { e.Phase = stop.StopComplete },
	}
	advance := func() {
		t.Helper()
		if err := f.store.AdvanceStop(ctx, r.OperationID, e); err != nil {
			t.Fatal(e.Phase, err)
		}
	}
	for _, step := range steps {
		if e.Phase == last {
			break
		}
		step()
		advance()
	}
	if phase == stop.StopUnresolved {
		e.Phase, e.UnresolvedAt, e.Uncertainty = stop.StopUnresolved, stop.StopEffectIntent, "stop_unconfirmed"
		advance()
	}
	return r
}

// Every phase an interrupted Stop can be left in. It restricts its own lifetime
// whatever is claimed, and a later one until a fresh start has proven it over.
// Releasing writes nothing, acknowledges nothing and permits nothing again.
func TestStopOfAnEarlierLifetimeBindsNoProvenFreshStart(t *testing.T) {
	for _, phase := range []stop.StopPhase{
		stop.StopAdmissionIntent, stop.StopEffectIntent, stop.StopAcknowledged, stop.StoppedSettingsIntent,
		stop.StoppedSettingsAcknowledged, stop.StopCleanupIntent, stop.StopCleanupAcknowledged, stop.StopUnresolved,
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
			if err := store.RefuseStopBeforeDispatch(ctx, r.OperationID); err == nil {
				t.Fatal("a released Stop was classified afresh")
			}
			if _, first, err := store.BeginStop(ctx, r); err != nil || first {
				t.Fatal("a released Stop was admitted again", err)
			}
			// A successor binds as any Stop does, and the released one stays.
			f.store = store
			admittedStop(t, f, 2)
			status, err := store.StopStatus(ctx)
			if err != nil || !status.Restricted || len(status.Ledger.Entries) != 2 || status.Ledger.Entries[0].Phase != phase {
				t.Fatal("successor", status, err)
			}
			if _, err := store.Status(ctx); err == nil {
				t.Fatal("the successor restricts nothing")
			}
			// The next lifetime reads both and is bound by the newest alone.
			next := restored(t, f)
			if held, err := next.SettleInheritedStop(ctx, true); err != nil || held {
				t.Fatal(held, err)
			}
		})
	}
}

// Damaged custody is refused as before: nothing releases what cannot be read.
func TestStopReleaseRefusesDamagedCustody(t *testing.T) {
	ctx := context.Background()
	f := fixtureState(t)
	approve(t, f)
	stopAt(t, f, 1, stop.StopEffectIntent)
	store := restored(t, f)
	if err := os.Remove(filepath.Join(f.root, stopWitnessName)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SettleInheritedStop(ctx, true); err == nil {
		t.Fatal("released over a missing witness")
	}
	if _, err := store.Status(ctx); err == nil {
		t.Fatal("admission without its witness")
	}
}
