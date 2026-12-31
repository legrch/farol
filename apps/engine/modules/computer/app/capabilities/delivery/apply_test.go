package delivery

import (
	"context"
	"errors"
	"reflect"
	"strconv"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/delivery"
)

func TestDeliveryApplyDispatchesOnceAndOffersOneReceipt(t *testing.T) {
	f := deliveryUnder(t)
	out, err := f.apply("one")
	if err != nil {
		t.Fatal(err)
	}
	pending := *f.store.snapshot.Pending
	want := Offer{Pending: pending, ReceiptID: "receipt-1", Outcome: completed(pending), Retention: durable}
	if !reflect.DeepEqual(out.Offer, want) || f.outcomes.executes != 1 || f.store.saves != 1 {
		t.Fatalf("%+v", out.Offer)
	}
	sent := applyCommand("one")
	if f.outcomes.request.Authority != sent.Publication || f.outcomes.request.WorkspaceID != sent.WorkspaceID || !reflect.DeepEqual(f.outcomes.request.Operation, sent.Operation) {
		t.Fatalf("dispatched %+v", f.outcomes.request)
	}
	if f.outcomes.selected != (capability.EditSelection{OperationID: fixtureID("one"), ProfileID: f.identity.ProfileID, OwnerID: f.identity.OwnerID, ComputerID: f.identity.ComputerID, ComputerGeneration: 7}) {
		t.Fatalf("selected %+v", f.outcomes.selected)
	}
	observed, err := f.observe(pending)
	if err != nil || !reflect.DeepEqual(observed.Offer, want) || f.minted != 1 {
		t.Fatal("offer changed", observed, err)
	}
	crossed := pending
	crossed.SubmittedAt = "2026-10-04T00:00:00Z"
	if err := f.ack("other", pending); !errors.Is(err, errInvalid) {
		t.Fatal("forged receipt", err)
	}
	if err := f.ack("receipt-1", crossed); !errors.Is(err, errInvalid) {
		t.Fatal("crossed pending", err)
	}
	for range 2 {
		if err := f.ack("receipt-1", pending); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.apply("one"); !errors.Is(err, errConsumed) {
		t.Fatal("replayed Apply", err)
	}
	if f.store.saves != 2 || f.store.snapshot.Pending != nil || f.outcomes.executes != 1 || f.outcomes.observes != 0 {
		t.Fatal("replay saved or executed")
	}
	if err := f.freeze(); err != nil {
		t.Fatal(err)
	}
}

// Order of the Apply refusals: frozen, then the replayed or full publication
// map, then initialization; a publication is reserved before the owner of the attempts is
// asked, so its refusal cannot be repaired under the same operation identity.
func TestDeliveryApplyPublicationReplayRules(t *testing.T) {
	t.Run("replayed-before-initialization", func(t *testing.T) {
		f := deliveryUnder(t)
		f.publications[fixtureID("one")] = applyCommand("one").Publication
		if _, err := f.apply("one"); !errors.Is(err, errConsumed) || f.store.loads != 0 {
			t.Fatal(err, f.store.loads)
		}
	})
	t.Run("full", func(t *testing.T) {
		f := deliveryUnder(t)
		for i := range maxAttempts {
			f.publications[strconv.Itoa(i)] = wire.Publication{}
		}
		if _, err := f.apply("one"); !errors.Is(err, errConsumed) || f.store.loads != 0 {
			t.Fatal(err, f.store.loads)
		}
	})
	t.Run("unreadable-generation", func(t *testing.T) {
		f := deliveryUnder(t)
		cmd := applyCommand("one")
		cmd.Publication.Generation = "x"
		if _, err := f.Apply(context.Background(), cmd); !errors.Is(err, errInvalid) || len(f.publications) != 0 {
			t.Fatal(err, len(f.publications))
		}
	})
	t.Run("refused-begin", func(t *testing.T) {
		f := deliveryUnder(t)
		f.store.snapshot.Current.Generation = 8
		if _, err := f.apply("one"); !errors.Is(err, errConflict) {
			t.Fatal(err)
		}
		f.store.snapshot.Current.Generation = 7
		if _, err := f.apply("one"); !errors.Is(err, errConsumed) || f.store.saves != 0 || f.outcomes.executes != 0 {
			t.Fatal("refused Apply was repaired", err)
		}
	})
	t.Run("not-written-pending", func(t *testing.T) {
		f := deliveryUnder(t)
		f.store.saveHook = func(context.Context, delivery.Change) (SaveResult, error) {
			return SaveResult{Publication: delivery.NotWritten}, nil
		}
		if _, err := f.apply("one"); !errors.Is(err, errNotWritten) || f.outcomes.executes != 0 {
			t.Fatal(err)
		}
		f.store.saveHook = nil
		if _, err := f.apply("one"); !errors.Is(err, errConsumed) || f.outcomes.executes != 0 {
			t.Fatal("refused Apply was repaired", err)
		}
		if err := f.freeze(); err != nil {
			t.Fatal("proven refusal blocked retirement", err)
		}
	})
}

// The edit an earlier engine lost: read as unknown, acknowledged and its folder
// checked again, it holds up neither the next edit nor retirement.
func TestDeliveryGoesOnAfterALostEdit(t *testing.T) {
	f := deliveryUnder(t)
	pending := retained(f.identity)
	f.store.snapshot.Pending = &pending
	out, err := f.observe(pending)
	if err != nil || out.Offer.Outcome.Phase != "outcome_unknown" {
		t.Fatal(out, err)
	}
	if err := f.ack(out.Offer.ReceiptID, pending); err != nil {
		t.Fatal(err)
	}
	if _, err := f.apply("too soon"); !errors.Is(err, errEffectUnsettled) || f.outcomes.executes != 0 {
		t.Fatal("an edit before the folder's check:", err)
	}
	f.store.check(request().WorkspaceID)
	next, err := f.apply("next")
	if err != nil || next.Offer.Outcome.Phase != "completed" || f.outcomes.executes != 1 ||
		f.outcomes.selected.OperationID != fixtureID("next") {
		t.Fatal(next, err)
	}
	if err := f.ack(next.Offer.ReceiptID, next.Offer.Pending); err != nil {
		t.Fatal(err)
	}
	if again, err := f.observe(pending); err != nil || again.Offer.Outcome.Phase != "outcome_unknown" {
		t.Fatal("the lost edit became known", again, err)
	}
	if err := f.freeze(); err != nil {
		t.Fatal(err)
	}
}

// A retained pending whose outcome nobody recorded refuses another edit from the
// first call on: it is observed, and nothing is saved or sent.
func TestDeliveryApplyOverARetainedPendingIsRefused(t *testing.T) {
	f := deliveryUnder(t)
	pending := retained(f.identity)
	f.store.snapshot.Pending = &pending
	if _, err := f.apply("one"); !errors.Is(err, errEffectUnsettled) {
		t.Fatal("a second edit over an unsettled pending", err)
	}
	if f.outcomes.observes != 1 || f.outcomes.executes != 0 || f.store.saves != 0 {
		t.Fatal("retained pending permitted an edit", f.outcomes.observes, f.outcomes.executes, f.store.saves)
	}
}

func TestDeliveryReceiptBoundAndIdentity(t *testing.T) {
	t.Run("full", func(t *testing.T) {
		f := deliveryUnder(t)
		for i := range maxAttempts {
			f.receipts[strconv.Itoa(i)] = &receipt{}
		}
		if _, err := f.apply("one"); !errors.Is(err, errCapacity) || f.store.snapshot.Pending == nil {
			t.Fatal(err)
		}
	})
	t.Run("crossed", func(t *testing.T) {
		f := deliveryUnder(t)
		out, err := f.apply("one")
		if err != nil {
			t.Fatal(err)
		}
		f.receipts[out.Offer.ReceiptID] = &receipt{}
		if _, err := f.observe(out.Offer.Pending); !errors.Is(err, errInvalid) {
			t.Fatal(err)
		}
	})
	for name, refusal := range map[string]error{"unminted": errors.New("no entropy"), "empty": nil} {
		t.Run(name, func(t *testing.T) {
			f := deliveryUnder(t)
			f.mint = func() (string, error) { return "", refusal }
			if _, err := f.apply("one"); !errors.Is(err, errFenced) || len(f.receipts) != 0 {
				t.Fatal(err)
			}
		})
	}
	t.Run("collision", func(t *testing.T) {
		f := deliveryUnder(t)
		held := &receipt{}
		f.receipts["receipt-1"] = held
		if _, err := f.apply("one"); !errors.Is(err, errFenced) || f.receipts["receipt-1"] != held {
			t.Fatal(err)
		}
	})
}
