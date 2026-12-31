package journal

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

func TestStopDuplicateIsObservationAndPendingBlocksOtherParent(t *testing.T) {
	r := stopTestRequest(1)
	l, fresh, err := (StopLedger{Entries: []StopEntry{}}).Begin(r)
	if err != nil || !fresh {
		t.Fatal(err)
	}
	_, fresh, err = l.Begin(r)
	if err != nil || fresh {
		t.Fatal("duplicate granted dispatch", err)
	}
	changed := r
	changed.CommandDigest = strings.Repeat("f", 64)
	if _, _, err = l.Begin(changed); !errors.Is(err, domain.ErrStopRefused) {
		t.Fatal(err)
	}
	if _, _, err = l.Begin(stopTestRequest(2)); !errors.Is(err, domain.ErrStopPending) {
		t.Fatal(err)
	}
}

func TestStopUnknownCannotAdvanceOrBeRefusedBeforeStop(t *testing.T) {
	r := stopTestRequest(1)
	l, _, _ := (StopLedger{Entries: []StopEntry{}}).Begin(r)
	e, _ := l.Find(r.OperationID)
	e.Phase = StopEffectIntent
	l = stopNext(t, l, e)
	refused := e
	refused.Phase = StopRefusedBeforeDispatch
	refused.Refusal = "cancelled_before_dispatch"
	if _, err := l.Update(r.OperationID, refused); !errors.Is(err, domain.ErrStopRefused) {
		t.Fatal("an admitted Stop cannot be declared undispatched", err)
	}
	e.Phase = StopUnresolved
	e.UnresolvedAt = StopEffectIntent
	e.Uncertainty = "stop_unconfirmed"
	l = stopNext(t, l, e)
	if !l.Pending() {
		t.Fatal("lost original Stop ACK released admission")
	}
	if _, err := e.Certificate(); !errors.Is(err, domain.ErrStopRefused) {
		t.Fatal(err)
	}
	if _, _, err := l.Begin(stopTestRequest(2)); !errors.Is(err, domain.ErrStopPending) {
		t.Fatal(err)
	}
	if _, err := l.Update(r.OperationID, e); !errors.Is(err, domain.ErrStopRefused) {
		t.Fatal("uncertain record redispatched", err)
	}
}

func TestStopKnownTerminalSuccessionIsBoundedWithoutEviction(t *testing.T) {
	l := StopLedger{Entries: []StopEntry{}}
	for i := 1; i <= MaxStopEntries; i++ {
		r := stopTestRequest(i)
		next, fresh, err := l.Begin(r)
		if err != nil || !fresh {
			t.Fatal(i, err)
		}
		l = next
		e, _ := l.Find(r.OperationID)
		e.Phase = StopRefusedBeforeDispatch
		e.Refusal = "cancelled_before_dispatch"
		l = stopNext(t, l, e)
		if l.Pending() {
			t.Fatal("known no-dispatch refusal remained pending")
		}
	}
	if _, _, err := l.Begin(stopTestRequest(MaxStopEntries + 1)); !errors.Is(err, domain.ErrStopCapacity) {
		t.Fatal(err)
	}
	if len(l.Entries) != MaxStopEntries {
		t.Fatal("custody evicted")
	}
	if _, err := l.Entries[0].Certificate(); !errors.Is(err, domain.ErrStopRefused) {
		t.Fatal("refusal created migration certificate")
	}
}

func TestStopUnconfirmedSettingsAndCleanupRemainPending(t *testing.T) {
	for _, selection := range []struct {
		phase  StopPhase
		reason string
	}{
		{StoppedSettingsIntent, "settings_unconfirmed"},
		{StopCleanupIntent, "cleanup_unconfirmed"},
	} {
		t.Run(string(selection.phase), func(t *testing.T) {
			r := stopTestRequest(1)
			full := stopCompleteFixture(t, r)
			e, _ := full.Find(r.OperationID)
			e.Phase = selection.phase
			e.CleanupAck = nil
			if selection.phase == StoppedSettingsIntent {
				e.SettingsAck = nil
			}
			l := StopLedger{Entries: []StopEntry{e}}
			if !l.Valid() {
				t.Fatal("invalid pending fixture")
			}
			e.Phase = StopUnresolved
			e.UnresolvedAt = selection.phase
			e.Uncertainty = selection.reason
			l = stopNext(t, l, e)
			if !l.Pending() {
				t.Fatal("uncertainty cleared admission")
			}
			if _, err := e.Certificate(); err == nil {
				t.Fatal("missing original ACK supplied a certificate")
			}
			if _, fresh, err := l.Begin(stopTestRequest(2)); !errors.Is(err, domain.ErrStopPending) || fresh {
				t.Fatal("second request dispatched", err)
			}
			_, fresh, err := l.Begin(r)
			if err != nil || fresh {
				t.Fatal("same original request was not observational", err)
			}
		})
	}
}

// A released entry restricts nothing and stays where it is: a successor is
// admitted after it and binds as any Stop. The release is never stored.
func TestStopReleasedEntryBindsNothingAndItsSuccessorTakesItsPlace(t *testing.T) {
	l, _, err := (StopLedger{Entries: []StopEntry{}}).Begin(stopTestRequest(1))
	if err != nil || !l.Pending() || !l.Unfinished() {
		t.Fatal(err)
	}
	released := l.Clone()
	released.Released = l.Entries[0].Request.OperationID
	if released.Pending() || !released.Unfinished() || !released.Clone().Valid() || released.Clone().Pending() {
		t.Fatal("a released entry still restricts, or passes for finished")
	}
	raw, err := json.Marshal(released)
	if err != nil || strings.Contains(string(raw), "eleased") {
		t.Fatal("the release was stored", string(raw), err)
	}
	next, admitted, err := released.Begin(stopTestRequest(2))
	if err != nil || !admitted || !next.Pending() || next.Released != "" || len(next.Entries) != 1 ||
		next.Entries[0].Request != stopTestRequest(2) || len(released.Entries) != 1 || released.Entries[0].Request != stopTestRequest(1) {
		t.Fatal(next, err)
	}
	two := StopLedger{Entries: []StopEntry{l.Entries[0], next.Entries[0]}}
	if two.Valid() {
		t.Fatal("two unfinished entries, which an earlier version refuses to read")
	}
	without, held := released.WithoutReleased()
	if !held || len(without.Entries) != 0 || without.Entries == nil || !without.Valid() || without.Unfinished() {
		t.Fatal(without, held)
	}
	if _, held := l.WithoutReleased(); held {
		t.Fatal("an entry that restricts was given up")
	}
}

// Making room takes the oldest history alone: nothing while an entry restricts,
// and never one that is kept.
func TestStopRetireTakesTheOldestEntryThatNothingKeeps(t *testing.T) {
	none := func(string) bool { return false }
	l := StopLedger{Entries: []StopEntry{}}
	for n := 1; n <= 3; n++ {
		next, _, err := l.Begin(stopTestRequest(n))
		if err != nil {
			t.Fatal(n, err)
		}
		if _, gone := next.Retire(none); gone {
			t.Fatal(n, "an entry went while one restricts")
		}
		e, _ := next.Find(stopTestRequest(n).OperationID)
		e.Phase, e.Refusal = StopRefusedBeforeDispatch, "cancelled_before_dispatch"
		l = stopNext(t, next, e)
	}
	left := func(l StopLedger) (ids []string) {
		for _, e := range l.Entries {
			ids = append(ids, e.Request.OperationID)
		}
		return ids
	}
	all := left(l)
	out, gone := l.Retire(none)
	if !gone || !slices.Equal(left(out), all[1:]) || !out.Valid() || out.Pending() || !slices.Equal(left(l), all) {
		t.Fatal(gone, left(out))
	}
	out, gone = l.Retire(func(id string) bool { return id == all[0] })
	if !gone || !slices.Equal(left(out), []string{all[0], all[2]}) {
		t.Fatal(gone, left(out))
	}
	if out, gone = l.Retire(func(string) bool { return true }); gone || !slices.Equal(left(out), all) {
		t.Fatal("a kept entry went", left(out))
	}
}
