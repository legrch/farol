package access

import (
	"context"
	"errors"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access/internal/fault"
)

func TestStopUpdateUnknownAfterRenameRemainsPendingThroughReopen(t *testing.T) {
	f := fixtureState(t)
	ctx := context.Background()
	r := admittedStop(t, f, 1)
	e, _ := f.store.stops.Find(r.OperationID)
	e.Phase = journal.StopEffectIntent
	f.faults.SyncDirectory = func(int) error { return unix.EIO }
	if err := f.store.AdvanceStop(ctx, r.OperationID, e); !fault.OutcomeUnknown(err) {
		t.Fatal("possible Stop intent rename was reclassified as safe", err)
	}
	if err := f.store.AdvanceStop(ctx, r.OperationID, e); err == nil {
		t.Fatal("original unknown update retried")
	}
	// The poisoned store still says why it refuses.
	if ledger, err := f.store.ObserveStopLedger(ctx); err == nil || !ledger.Pending() {
		t.Fatal("what was last known of the pending Stop is gone", ledger, err)
	}
	reopened := restored(t, f)
	s, err := reopened.StopStatus(ctx)
	if err != nil || !s.Restricted || s.Ledger.Entries[0].Phase != journal.StopEffectIntent {
		t.Fatal("visible rename was not retained as original pending custody", err)
	}
}

func TestStopCompletedWithOriginalACKsCannotBeRecastAsChildAdmission(t *testing.T) {
	f := fixtureState(t)
	r := admittedStop(t, f, 1)
	ctx := context.Background()
	// Simulate the protected original phase records only. No native/Settings
	// effect, real ACK or production linkage is asserted by this fixture.
	next, _ := f.store.stops.Find(r.OperationID)
	next.Phase = journal.StopComplete
	if err := f.store.AdvanceStop(ctx, r.OperationID, next); err == nil {
		t.Fatal("terminal certificate without effect ACKs was accepted")
	}
}

func TestStopCancelledAdvanceBeforePublicationRevokesOriginalRuntimeRight(t *testing.T) {
	f := fixtureState(t)
	r := admittedStop(t, f, 1)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	entry, _ := f.store.stops.Find(r.OperationID)
	entry.Phase = journal.StopEffectIntent
	if err := f.store.AdvanceStop(ctx, r.OperationID, entry); err == nil {
		t.Fatal("cancelled phase call was accepted")
	}
	if f.store.activeStopID != "" || !f.store.poisoned {
		t.Fatal("cancelled original retained transient effect rights")
	}
	reopened := restored(t, f)
	state, err := reopened.StopStatus(context.Background())
	if err != nil || !state.Restricted ||
		state.Ledger.Entries[0].Phase != journal.StopAdmissionIntent ||
		reopened.activeStopID != "" {
		t.Fatal("cancellation became replayable after restart", err)
	}
	if err := reopened.AdvanceStop(context.Background(), r.OperationID, entry); !errors.Is(err, domain.ErrStopRefused) {
		t.Fatal("reopened cancelled parent advanced its old intent", err)
	}
}

func TestStopUnknownPublicationRevokesRightWithoutReplayingAfterReopen(t *testing.T) {
	f := fixtureState(t)
	r := admittedStop(t, f, 1)
	f.faults.SyncDirectory = func(int) error { return unix.EIO }
	entry, _ := f.store.stops.Find(r.OperationID)
	entry.Phase = journal.StopEffectIntent
	if err := f.store.AdvanceStop(context.Background(), r.OperationID, entry); !fault.OutcomeUnknown(err) {
		t.Fatal("possibly published original intent was not outcome-unknown", err)
	}
	if f.store.activeStopID != "" || !f.store.poisoned {
		t.Fatal("unknown persistence left a runtime dispatch right")
	}
	if err := f.store.AdvanceStop(context.Background(), r.OperationID, entry); err == nil {
		t.Fatal("unknown original was replayed in poisoned lifetime")
	}
	reopened := restored(t, f)
	state, err := reopened.StopStatus(context.Background())
	if err != nil || !state.Restricted ||
		state.Ledger.Entries[0].Phase != journal.StopEffectIntent ||
		reopened.activeStopID != "" {
		t.Fatal("reopen lost unknown original phase", err)
	}
	if err := refuseStop(context.Background(), reopened, r.OperationID); !errors.Is(err, domain.ErrStopRefused) {
		t.Fatal("recovered uncertain Stop invented pre-dispatch refusal", err)
	}
}
