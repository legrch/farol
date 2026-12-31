package delivery

import (
	"errors"
	"fmt"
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
	if _, err := f.observe(out.Offer.Pending); !errors.Is(err, errEffectUnsettled) {
		t.Fatal("observe", err)
	}
	// ACK answers invalid, not unsettled, once frozen.
	if err := f.ack(out.Offer.ReceiptID, out.Offer.Pending); !errors.Is(err, errInvalid) {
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
	if _, err := f.observe(retained(f.identity)); !errors.Is(err, errEffectUnsettled) {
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
