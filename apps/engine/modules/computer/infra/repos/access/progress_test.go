package access

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	"golang.org/x/sys/unix"
)

func TestStopUpdateUnknownAfterRenameRemainsPendingThroughReopen(t *testing.T) {
	f := fixtureState(t)
	ctx := context.Background()
	r := admittedStop(t, f, 1)
	e, _ := f.store.stops.Find(r.OperationID)
	e.Phase = journal.StopEffectIntent
	f.store.disk.syncDirectory = func(int) error { return unix.EIO }
	if err := f.store.AdvanceStop(ctx, r.OperationID, e); !OutcomeUnknown(err) {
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

// These real-Store fixtures prove runtime ownership without replaying a native
// Stop, Settings publication, or RPC. They do not qualify the production route.
func TestStopReopenedOriginalCannotAdvanceOrRefuseWithIdenticalApprovalBytes(t *testing.T) {
	f := fixtureState(t)
	approve(t, f)
	r := admittedStop(t, f, 1)
	originalDigest, originalRevision := f.store.digest, f.store.current.Revision
	reopened := restored(t, f)
	if f.store.activeStopID != "" {
		t.Fatal("retired Store retained an original lifetime right")
	}
	ctx := context.Background()
	if reopened.activeStopID != "" {
		t.Fatal("restoration minted original effect rights")
	}
	observed, first, err := reopened.BeginStop(ctx, r)
	if err != nil || first || observed.Phase != journal.StopAdmissionIntent ||
		reopened.activeStopID != "" {
		t.Fatal("same UUID observation minted a dispatch right", err)
	}
	original := observed.Clone()
	original.Phase = journal.StopEffectIntent
	if err := reopened.AdvanceStop(ctx, r.OperationID, original); !errors.Is(err, domain.ErrStopRefused) {
		t.Fatal("reopened owner advanced original Stop", err)
	}
	if err := refuseStop(ctx, reopened, r.OperationID); !errors.Is(err, domain.ErrStopRefused) {
		t.Fatal("reopened owner fabricated no-dispatch proof", err)
	}
	if reopened.digest != originalDigest || reopened.current.Revision != originalRevision {
		t.Fatal("original approval changed instead of retaining custody")
	}
	state, err := reopened.StopStatus(ctx)
	if err != nil || !state.Restricted || len(state.Ledger.Entries) != 1 ||
		state.Ledger.Entries[0].Phase != journal.StopAdmissionIntent {
		t.Fatal("restored admission was lost after refused advancement", err)
	}
	if _, nextFirst, err := reopened.BeginStop(ctx, stopStoreRequest(f, 2)); !errors.Is(err, domain.ErrStopPending) || nextFirst {
		t.Fatal("new original admitted despite retained pending custody", err)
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

func TestStopLateCancellationAfterPhasePublicationRevokesRightAndPreservesOriginal(t *testing.T) {
	f := fixtureState(t)
	r := admittedStop(t, f, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f.store.disk.syncDirectory = func(fd int) error {
		if err := unix.Fsync(fd); err != nil {
			return err
		}
		cancel() // the original phase can become visible, but not a new permit
		return nil
	}
	entry, _ := f.store.stops.Find(r.OperationID)
	entry.Phase = journal.StopEffectIntent
	if err := f.store.AdvanceStop(ctx, r.OperationID, entry); !errors.Is(err, domain.ErrStopUnknown) {
		t.Fatal("late cancellation after original publication did not return unknown", err)
	}
	if f.store.activeStopID != "" || !f.store.poisoned {
		t.Fatal("late cancellation retained a usable runtime right")
	}
	reopened := restored(t, f)
	state, err := reopened.StopStatus(context.Background())
	if err != nil || !state.Restricted ||
		state.Ledger.Entries[0].Phase != journal.StopEffectIntent ||
		reopened.activeStopID != "" {
		t.Fatal("restart failed to retain the original effect intent", err)
	}
	if err := reopened.AdvanceStop(context.Background(), r.OperationID, entry); !errors.Is(err, domain.ErrStopRefused) {
		t.Fatal("late-cancelled original was dispatched twice after reopen", err)
	}
	if _, first, err := reopened.BeginStop(context.Background(), r); err != nil || first {
		t.Fatal("observing cancelled original generated a new first permit", err)
	}
}

func TestStopUnknownPublicationRevokesRightWithoutReplayingAfterReopen(t *testing.T) {
	f := fixtureState(t)
	r := admittedStop(t, f, 1)
	f.store.disk.syncDirectory = func(int) error { return unix.EIO }
	entry, _ := f.store.stops.Find(r.OperationID)
	entry.Phase = journal.StopEffectIntent
	if err := f.store.AdvanceStop(context.Background(), r.OperationID, entry); !OutcomeUnknown(err) {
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
