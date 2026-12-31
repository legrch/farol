package delivery

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// A retained pending is reconciled by exact observation before this lifetime may
// retire: nothing is edited and no permit is rebuilt.
func TestDeliveryRetirementObservesRetainedPending(t *testing.T) {
	for _, known := range []bool{false, true} {
		t.Run(fmt.Sprint("known-", known), func(t *testing.T) {
			f := deliveryUnder(t)
			pending := retained(f.identity)
			f.store.snapshot.Pending = &pending
			if known {
				f.outcomes.out = completed(pending)
			}
			err := f.freeze()
			if known && err != nil || !known && !errors.Is(err, errEffectUnsettled) {
				t.Fatal(err)
			}
			if f.outcomes.observes != 1 || f.outcomes.executes != 0 || f.store.saves != 0 {
				t.Fatal("reconciliation was not observation only", f.outcomes.observes, f.outcomes.executes, f.store.saves)
			}
			if f.outcomes.observation != (capability.EditObservation{WorkspaceID: pending.WorkspaceID, RelativePath: pending.RelativePath}) || f.outcomes.selected.ComputerGeneration != 3 {
				t.Fatal("observed another identity")
			}
		})
	}
}

func TestDeliveryFreezeRefusesEveryCall(t *testing.T) {
	f := deliveryUnder(t)
	out, err := f.apply("one")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.freeze(); err != nil {
		t.Fatal(err)
	}
	loads, saves := f.store.loads, f.store.saves
	if _, err := f.apply("two"); !errors.Is(err, errEffectUnsettled) {
		t.Fatal("apply", err)
	}
	if _, err := f.observe(out.Receipt.Pending); !errors.Is(err, errEffectUnsettled) {
		t.Fatal("observe", err)
	}
	// ACK answers invalid, not unsettled, once frozen.
	if err := f.ack(out.Receipt.ID, out.Receipt.Pending); !errors.Is(err, errInvalid) {
		t.Fatal("ack", err)
	}
	if f.store.loads != loads || f.store.saves != saves || f.outcomes.executes != 1 {
		t.Fatal("frozen delivery performed IO")
	}
}

// Freezing is permanent even when the owner never initialized.
func TestDeliveryFailedFreezeStaysFrozen(t *testing.T) {
	f := deliveryUnder(t)
	lost := errors.New("lost load")
	f.dependencies.Store = deliveryLost{f.store, lost}
	var err error
	if f.Capability, err = New(f.dependencies); err != nil {
		t.Fatal(err)
	}
	if err := f.freeze(); !errors.Is(err, lost) {
		t.Fatal(err)
	}
	if _, err := f.apply("one"); !errors.Is(err, errEffectUnsettled) {
		t.Fatal("apply after failed freeze", err)
	}
	if _, err := f.observe(pendingOf(retained(f.identity))); !errors.Is(err, errEffectUnsettled) {
		t.Fatal("observe after failed freeze", err)
	}
	if f.store.loads != 1 {
		t.Fatal("frozen delivery performed IO", f.store.loads)
	}
	// Retirement itself may be asked again, and reads again.
	if err := f.freeze(); !errors.Is(err, lost) || f.store.loads != 2 {
		t.Fatal(err, f.store.loads)
	}
}

// A check of the folder settles nothing that the window was not told or did not
// acknowledge.
func TestAFolderCheckLiftsNoFenceOfAnUnreadOutcome(t *testing.T) {
	for _, read := range []bool{false, true} {
		s, store, o := setup(t)
		p := begin(t, s, "op")
		o.out = p.Binding().Unknown()
		if _, err := s.execute(context.Background(), p, reserved(p)); err != nil {
			t.Fatal(err)
		}
		if read {
			if _, err := s.offer(context.Background(), p.Binding()); err != nil {
				t.Fatal(err)
			}
		}
		store.check(request().WorkspaceID)
		_, err := s.begin(context.Background(), selected(s, "next"), request())
		requireError(t, err, errEffectUnsettled)
		requireError(t, s.freeze(context.Background()), errEffectUnsettled)
		if o.executes != 1 {
			t.Fatal(read, "a second edit was sent")
		}
	}
}

// lost is an edit of unknown outcome in a folder, acknowledged by the window.
func lost(t *testing.T, s *owner, o *outcomePort, id, folder string) {
	t.Helper()
	edit := request()
	edit.WorkspaceID = folder
	p, err := s.begin(context.Background(), selected(s, id), edit)
	if err != nil {
		t.Fatal(err)
	}
	o.out = p.Binding().Unknown()
	if _, err = s.execute(context.Background(), p, reserved(p)); err != nil {
		t.Fatal(err)
	}
	r, err := s.offer(context.Background(), p.Binding())
	if err != nil {
		t.Fatal(err)
	}
	if err = s.ack(context.Background(), r); err != nil {
		t.Fatal(err)
	}
}

// Two edits were lost in two folders. Each folder settles its own edit once it is
// checked, whichever came last, or once it is no longer approved.
func TestEachLostEditIsSettledByItsOwnFolder(t *testing.T) {
	first, second := fixtureID("workspace"), fixtureID("elsewhere")
	remove := func(m *memoryStore, folder string) {
		m.snapshot.Revision++
		m.snapshot.Folders = maps.Clone(m.snapshot.Folders)
		delete(m.snapshot.Folders, folder)
	}
	for name, row := range map[string]struct {
		after func(*memoryStore)
		clean bool
	}{
		"both checked, the first one first": {func(m *memoryStore) { m.check(first); m.check(second) }, true},
		"both checked, the first one last":  {func(m *memoryStore) { m.check(second); m.check(first) }, true},
		"one checked, the other removed":    {func(m *memoryStore) { m.check(second); remove(m, first) }, true},
		"both removed":                      {func(m *memoryStore) { remove(m, second); remove(m, first) }, true},
		"only the second checked":           {func(m *memoryStore) { m.check(second) }, false},
		"only the first removed":            {func(m *memoryStore) { remove(m, first) }, false},
	} {
		s, store, o := setup(t)
		lost(t, s, o, "one", first)
		// The check of the second folder admits an edit there.
		store.check(second)
		lost(t, s, o, "two", second)
		row.after(store)
		executes, saves := o.executes, store.saves
		if err := s.freeze(context.Background()); (err == nil) != row.clean {
			t.Error(name, err)
		}
		// Their owner judges its records after this, so each is read once more.
		read := 0
		if row.clean {
			read = 2
		}
		if o.observes != read || o.executes != executes || store.saves != saves {
			t.Error(name, o.observes, o.executes, store.saves)
		}
	}
}

// Retirement that cannot read whether the folder was checked is not a clean one.
func TestAnUnreadFolderCheckKeepsRetirementFenced(t *testing.T) {
	s, store, o := setup(t)
	p := begin(t, s, "op")
	o.out = p.Binding().Unknown()
	if _, err := s.execute(context.Background(), p, reserved(p)); err != nil {
		t.Fatal(err)
	}
	r, err := s.offer(context.Background(), p.Binding())
	if err != nil {
		t.Fatal(err)
	}
	if err = s.ack(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	store.check(request().WorkspaceID)
	ctx, cancel := context.WithCancel(context.Background())
	store.loadHook = func(context.Context) { cancel() }
	requireError(t, s.freeze(ctx), context.Canceled)
}
