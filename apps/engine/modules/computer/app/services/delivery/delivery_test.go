package delivery

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"testing"

	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// The same pure storage and outcome fixtures as the Service tests; no
// filesystem, transport or native evidence is claimed.
type heldGate struct{ held bool }

func (g *heldGate) Lock() {
	if g.held {
		panic("delivery gate reentered")
	}
	g.held = true
}
func (g *heldGate) Unlock() { g.held = false }

type deliveryLost struct {
	*memoryStore
	err error
}

func (s deliveryLost) Load(context.Context) (Snapshot, error) {
	s.loads++
	return Snapshot{}, s.err
}

type deliveryUnderTest struct {
	*Delivery
	store         *memoryStore
	outcomes      *outcomePort
	gate, service *heldGate
	identity      Identity
	minted        int
	mint          func() (string, error)
	dependencies  DeliveryDependencies
}

func deliveryUnder(t *testing.T) *deliveryUnderTest {
	t.Helper()
	identity := Identity{ProfileID: fixtureID("profile"), OwnerID: "owner", ComputerID: fixtureID("computer"), Generation: 7}
	f := &deliveryUnderTest{store: &memoryStore{snapshot: Snapshot{Revision: 10, Current: identity, Folders: approved()}}, outcomes: &outcomePort{}, gate: &heldGate{}, service: &heldGate{}, identity: identity}
	f.mint = func() (string, error) { f.minted++; return "receipt-" + strconv.Itoa(f.minted), nil }
	f.outcomes.executeHook = func() { f.outcomes.out = completed(*f.store.snapshot.Pending) }
	f.dependencies = DeliveryDependencies{Identity: Identity{ProfileID: identity.ProfileID, OwnerID: identity.OwnerID, ComputerID: identity.ComputerID},
		Gate: f.gate, ServiceGate: f.service, Store: f.store, Outcomes: f.outcomes, Clock: fixedClock{}, NewID: func() (string, error) { return f.mint() }}
	var err error
	if f.Delivery, err = NewDelivery(f.dependencies); err != nil {
		t.Fatal(err)
	}
	return f
}
func (f *deliveryUnderTest) freeze() error {
	_, err := f.FreezeForRetirement(context.Background(), FreezeForRetirementCommand{})
	return err
}
func (f *deliveryUnderTest) apply(id string) (*ApplyResult, error) {
	return f.Apply(context.Background(), applyCommand(id))
}
func (f *deliveryUnderTest) observe(p Pending) (*ObserveResult, error) {
	return f.Observe(context.Background(), ObserveCommand{Pending: p})
}
func (f *deliveryUnderTest) ack(id string, p Pending) error {
	_, err := f.Acknowledge(context.Background(), AcknowledgeCommand{ReceiptID: id, Pending: p})
	return err
}
func applyCommand(id string) ApplyCommand {
	return ApplyCommand{OperationID: fixtureID(id), Publication: connector.Publication{Fence: "2", StoreRevision: "3", SettingsRevision: "4", Generation: "7", ApprovalDigest: "digest", PublishOperationID: "publish"},
		WorkspaceID: request().WorkspaceID, Operation: request().Operation}
}
func retained(s Identity) Pending {
	r := request()
	return Pending{Backend: "go-owner-v2", OperationID: fixtureID("retained"), ProfileID: s.ProfileID, WorkspaceID: r.WorkspaceID, RelativePath: r.Operation.RelativePath, ComputerGeneration: 3, BeforeSHA256: r.Operation.ExpectedSHA256, SubmittedAt: "2026-10-04T00:00:00.123456789Z"}
}

func TestDeliveryApplyDispatchesOnceAndOffersOneReceipt(t *testing.T) {
	f := deliveryUnder(t)
	out, err := f.apply("one")
	if err != nil {
		t.Fatal(err)
	}
	pending := *f.store.snapshot.Pending
	want := Offer{Pending: pending, ReceiptID: "receipt-1", Outcome: completed(pending), Retention: Durable}
	if !reflect.DeepEqual(out.Offer, want) || f.outcomes.executes != 1 || f.store.saves != 1 {
		t.Fatalf("%+v", out.Offer)
	}
	sent := applyCommand("one")
	if f.outcomes.request.Authority != sent.Publication || f.outcomes.request.WorkspaceID != sent.WorkspaceID || !reflect.DeepEqual(f.outcomes.request.Operation, sent.Operation) {
		t.Fatalf("dispatched %+v", f.outcomes.request)
	}
	if f.outcomes.selected != (Selection{OperationID: fixtureID("one"), ProfileID: f.identity.ProfileID, OwnerID: f.identity.OwnerID, ComputerID: f.identity.ComputerID, ComputerGeneration: 7}) {
		t.Fatalf("selected %+v", f.outcomes.selected)
	}
	observed, err := f.observe(pending)
	if err != nil || !reflect.DeepEqual(observed.Offer, want) || f.minted != 1 {
		t.Fatal("offer changed", observed, err)
	}
	crossed := pending
	crossed.SubmittedAt = "2026-10-04T00:00:00Z"
	if err := f.ack("other", pending); !errors.Is(err, ErrInvalid) {
		t.Fatal("forged receipt", err)
	}
	if err := f.ack("receipt-1", crossed); !errors.Is(err, ErrInvalid) {
		t.Fatal("crossed pending", err)
	}
	for range 2 {
		if err := f.ack("receipt-1", pending); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.apply("one"); !errors.Is(err, ErrConsumed) {
		t.Fatal("replayed Apply", err)
	}
	if f.store.saves != 2 || f.store.snapshot.Pending != nil || f.outcomes.executes != 1 || f.outcomes.observes != 0 {
		t.Fatal("replay saved or executed")
	}
	if err := f.freeze(); err != nil {
		t.Fatal(err)
	}
}

// Storage and outcomes run with both gates held, and the two are not one.
func TestDeliveryHoldsItsOwnGateAroundThePorts(t *testing.T) {
	f := deliveryUnder(t)
	calls := 0
	f.store.loadHook = func(context.Context) {
		calls++
		if !f.gate.held {
			t.Error("storage read outside the delivery gate")
		}
	}
	dispatch := f.outcomes.executeHook
	f.outcomes.executeHook = func() {
		if !f.gate.held || !f.service.held {
			t.Error("dispatch outside its gates")
		}
		dispatch()
	}
	if _, err := f.apply("one"); err != nil || calls == 0 || f.gate.held || f.service.held {
		t.Fatal(calls, err)
	}
}

func TestDeliveryRefusesIncompleteDependencies(t *testing.T) {
	complete := deliveryUnder(t).dependencies
	for name, drop := range map[string]func(*DeliveryDependencies){
		"gate": func(d *DeliveryDependencies) { d.Gate = nil }, "service-gate": func(d *DeliveryDependencies) { d.ServiceGate = nil },
		"store": func(d *DeliveryDependencies) { d.Store = nil }, "outcomes": func(d *DeliveryDependencies) { d.Outcomes = nil },
		"clock": func(d *DeliveryDependencies) { d.Clock = nil }, "ids": func(d *DeliveryDependencies) { d.NewID = nil },
	} {
		d := complete
		drop(&d)
		if owner, err := NewDelivery(d); owner != nil || !errors.Is(err, ErrInvalid) {
			t.Fatal(name, owner, err)
		}
	}
	var absent *Delivery
	if out, err := absent.FreezeForRetirement(context.Background(), FreezeForRetirementCommand{}); out == nil || err != nil {
		t.Fatal(out, err)
	}
}

// What the first successful Load holds decides for this lifetime: a refusal of
// it reloads nothing and reserves no publication.
func TestDeliveryInitializationFailureIsSticky(t *testing.T) {
	for name, attempt := range map[string]struct {
		change func(*deliveryUnderTest)
		want   error
	}{
		"profile":  {func(f *deliveryUnderTest) { f.store.snapshot.Current.ProfileID = fixtureID("other") }, ErrFenced},
		"owner":    {func(f *deliveryUnderTest) { f.store.snapshot.Current.OwnerID = "other" }, ErrFenced},
		"computer": {func(f *deliveryUnderTest) { f.store.snapshot.Current.ComputerID = fixtureID("other") }, ErrFenced},
		"identity": {func(f *deliveryUnderTest) { f.store.snapshot.Current.Generation = 0 }, ErrInvalid},
		"retained-pending": {func(f *deliveryUnderTest) {
			pending := retained(f.identity)
			pending.Backend = "legacy"
			f.store.snapshot.Pending = &pending
		}, ErrInvalid},
		"another pending by the second read": {func(f *deliveryUnderTest) {
			pending := retained(f.identity)
			f.store.snapshot.Pending = &pending
			f.store.loadHook = func(context.Context) {
				if f.store.loads == 2 {
					other := pending
					other.OperationID = fixtureID("other")
					f.store.snapshot.Pending = &other
				}
			}
		}, ErrConflict},
		"an observation of another edit": {func(f *deliveryUnderTest) {
			pending := retained(f.identity)
			f.store.snapshot.Pending = &pending
			other := pending
			other.OperationID = fixtureID("other")
			f.outcomes.out = completed(other)
		}, ErrInvalid},
	} {
		t.Run(name, func(t *testing.T) {
			f := deliveryUnder(t)
			attempt.change(f)
			var err error
			if f.Delivery, err = NewDelivery(f.dependencies); err != nil || f.store.loads != 0 {
				t.Fatal("construction read storage", err)
			}
			var unread *Unread
			if _, err := f.apply("one"); !errors.Is(err, attempt.want) || errors.As(err, &unread) {
				t.Fatalf("first: %v", err)
			}
			loads := f.store.loads
			if _, err := f.apply("one"); !errors.Is(err, attempt.want) {
				t.Fatalf("second: %v", err)
			}
			if _, err := f.observe(retained(f.identity)); !errors.Is(err, attempt.want) {
				t.Fatalf("observe: %v", err)
			}
			if err := f.freeze(); !errors.Is(err, attempt.want) {
				t.Fatalf("freeze: %v", err)
			}
			if f.store.loads != loads || f.store.saves != 0 || f.outcomes.executes != 0 {
				t.Fatal("initialization repeated IO")
			}
		})
	}
}

// down is a store whose reads fail while err is set.
type deliveryDown struct {
	*memoryStore
	err *error
}

func (s deliveryDown) Load(ctx context.Context) (Snapshot, error) {
	if *s.err != nil {
		s.loads++
		return Snapshot{}, *s.err
	}
	return s.memoryStore.Load(ctx)
}

// A load is a pure read: its failure is the answer of that call alone, and only
// an Apply can say that it saved and sent nothing.
func TestDeliveryReadsAgainAfterAFailedLoad(t *testing.T) {
	f := deliveryUnder(t)
	lost := errors.New("lost load")
	down := lost
	f.dependencies.Store = deliveryDown{f.store, &down}
	var err error
	if f.Delivery, err = NewDelivery(f.dependencies); err != nil {
		t.Fatal(err)
	}
	pending := retained(f.identity)
	f.store.snapshot.Pending = &pending
	f.outcomes.out = completed(pending)
	var unread *Unread
	if _, err := f.apply("one"); !errors.As(err, &unread) || !errors.Is(err, lost) || err.Error() != lost.Error() {
		t.Fatal("apply:", err)
	}
	if _, err := f.observe(pending); err != lost {
		t.Fatal("observe:", err)
	}
	if f.store.loads != 2 || f.store.saves != 0 || f.outcomes.executes != 0 || len(f.publications) != 0 {
		t.Fatal("a failed load had an effect", f.store.loads, f.store.saves)
	}
	down = nil
	out, err := f.observe(pending)
	if err != nil || out.Offer.ReceiptID == "" {
		t.Fatal("the pending edit:", out, err)
	}
	if err := f.ack(out.Offer.ReceiptID, pending); err != nil {
		t.Fatal(err)
	}
	if _, err := f.apply("one"); err != nil || f.outcomes.executes != 1 {
		t.Fatal("the next edit:", err, f.outcomes.executes)
	}
}

type deliveryCut struct {
	*memoryStore
	cancel context.CancelFunc
}

func (s deliveryCut) Load(ctx context.Context) (Snapshot, error) {
	s.cancel()
	if err := ctx.Err(); err != nil {
		return Snapshot{}, err
	}
	return s.memoryStore.Load(ctx)
}

// One request that ends while the store is first read must not switch the
// owner off for the rest of its lifetime.
func TestDeliveryReadsAgainAfterACancelledFirstLoad(t *testing.T) {
	f := deliveryUnder(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f.dependencies.Store = deliveryCut{f.store, cancel}
	var err error
	if f.Delivery, err = NewDelivery(f.dependencies); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Apply(ctx, applyCommand("one")); !errors.Is(err, context.Canceled) || f.store.saves != 0 || f.outcomes.executes != 0 {
		t.Fatal("cancelled:", err, f.store.saves, f.outcomes.executes)
	}
	if _, err := f.apply("one"); err != nil || f.outcomes.executes != 1 {
		t.Fatal("the next request:", err, f.outcomes.executes)
	}
}

// Order of the Apply refusals: frozen, then the replayed or full publication
// map, then initialization; a publication is reserved before the Service is
// asked, so its refusal cannot be repaired under the same operation identity.
func TestDeliveryApplyPublicationReplayRules(t *testing.T) {
	t.Run("replayed-before-initialization", func(t *testing.T) {
		f := deliveryUnder(t)
		f.publications[fixtureID("one")] = applyCommand("one").Publication
		if _, err := f.apply("one"); !errors.Is(err, ErrConsumed) || f.store.loads != 0 {
			t.Fatal(err, f.store.loads)
		}
	})
	t.Run("full", func(t *testing.T) {
		f := deliveryUnder(t)
		for i := range MaxAttempts {
			f.publications[strconv.Itoa(i)] = connector.Publication{}
		}
		if _, err := f.apply("one"); !errors.Is(err, ErrConsumed) || f.store.loads != 0 {
			t.Fatal(err, f.store.loads)
		}
	})
	t.Run("unreadable-generation", func(t *testing.T) {
		f := deliveryUnder(t)
		cmd := applyCommand("one")
		cmd.Publication.Generation = "x"
		if _, err := f.Apply(context.Background(), cmd); !errors.Is(err, ErrInvalid) || len(f.publications) != 0 {
			t.Fatal(err, len(f.publications))
		}
	})
	t.Run("refused-begin", func(t *testing.T) {
		f := deliveryUnder(t)
		f.store.snapshot.Current.Generation = 8
		if _, err := f.apply("one"); !errors.Is(err, ErrConflict) {
			t.Fatal(err)
		}
		f.store.snapshot.Current.Generation = 7
		if _, err := f.apply("one"); !errors.Is(err, ErrConsumed) || f.store.saves != 0 || f.outcomes.executes != 0 {
			t.Fatal("refused Apply was repaired", err)
		}
	})
	t.Run("not-written-pending", func(t *testing.T) {
		f := deliveryUnder(t)
		f.store.saveHook = func(context.Context, Change) (SaveResult, error) { return SaveResult{Publication: NotWritten}, nil }
		if _, err := f.apply("one"); !errors.Is(err, ErrNotWritten) || f.outcomes.executes != 0 {
			t.Fatal(err)
		}
		f.store.saveHook = nil
		if _, err := f.apply("one"); !errors.Is(err, ErrConsumed) || f.outcomes.executes != 0 {
			t.Fatal("refused Apply was repaired", err)
		}
		if err := f.freeze(); err != nil {
			t.Fatal("proven refusal blocked retirement", err)
		}
	})
}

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
			if known && err != nil || !known && !errors.Is(err, ErrEffectUnsettled) {
				t.Fatal(err)
			}
			if f.outcomes.observes != 1 || f.outcomes.executes != 0 || f.store.saves != 0 {
				t.Fatal("reconciliation was not observation only", f.outcomes.observes, f.outcomes.executes, f.store.saves)
			}
			if f.outcomes.observation != (Observation{WorkspaceID: pending.WorkspaceID, RelativePath: pending.RelativePath}) || f.outcomes.selected.ComputerGeneration != 3 {
				t.Fatal("observed another identity")
			}
		})
	}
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
	if _, err := f.apply("too soon"); !errors.Is(err, ErrEffectUnsettled) || f.outcomes.executes != 0 {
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
	if _, err := f.apply("two"); !errors.Is(err, ErrEffectUnsettled) {
		t.Fatal("apply", err)
	}
	if _, err := f.observe(out.Offer.Pending); !errors.Is(err, ErrEffectUnsettled) {
		t.Fatal("observe", err)
	}
	// ACK answers invalid, not unsettled, once frozen.
	if err := f.ack(out.Offer.ReceiptID, out.Offer.Pending); !errors.Is(err, ErrInvalid) {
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
	if f.Delivery, err = NewDelivery(f.dependencies); err != nil {
		t.Fatal(err)
	}
	if err := f.freeze(); !errors.Is(err, lost) {
		t.Fatal(err)
	}
	if _, err := f.apply("one"); !errors.Is(err, ErrEffectUnsettled) {
		t.Fatal("apply after failed freeze", err)
	}
	if _, err := f.observe(retained(f.identity)); !errors.Is(err, ErrEffectUnsettled) {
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

func TestDeliveryACKRefusals(t *testing.T) {
	t.Run("before-initialization", func(t *testing.T) {
		f := deliveryUnder(t)
		if err := f.ack("receipt", retained(f.identity)); !errors.Is(err, ErrInvalid) || f.store.loads != 0 {
			t.Fatal(err, f.store.loads)
		}
	})
	t.Run("replaced-pending", func(t *testing.T) {
		f := deliveryUnder(t)
		out, err := f.apply("one")
		if err != nil {
			t.Fatal(err)
		}
		f.store.snapshot.Pending = nil
		if err := f.ack(out.Offer.ReceiptID, out.Offer.Pending); !errors.Is(err, ErrConflict) {
			t.Fatal(err)
		}
	})
	t.Run("not-written", func(t *testing.T) {
		f := deliveryUnder(t)
		out, err := f.apply("one")
		if err != nil {
			t.Fatal(err)
		}
		f.store.saveHook = func(context.Context, Change) (SaveResult, error) { return SaveResult{Publication: NotWritten}, nil }
		if err := f.ack(out.Offer.ReceiptID, out.Offer.Pending); !errors.Is(err, ErrNotWritten) {
			t.Fatal(err)
		}
		f.store.saveHook = nil
		saves := f.store.saves
		if err := f.ack(out.Offer.ReceiptID, out.Offer.Pending); !errors.Is(err, ErrNotWritten) || f.store.saves != saves {
			t.Fatal("refused ACK was retried", err)
		}
	})
}

func TestDeliveryPreparedOutcomeIsPendingWithoutReceipt(t *testing.T) {
	f := deliveryUnder(t)
	pending := retained(f.identity)
	f.store.snapshot.Pending = &pending
	f.outcomes.out = &Outcome{OperationID: pending.OperationID, WorkspaceID: pending.WorkspaceID, ComputerGeneration: pending.ComputerGeneration, Phase: "prepared", Publication: "durable"}
	out, err := f.observe(pending)
	if err != nil || !reflect.DeepEqual(out.Offer, Offer{Pending: pending}) || f.minted != 0 || len(f.receipts) != 0 || f.store.saves != 0 {
		t.Fatalf("prepared %+v %v", out, err)
	}
}

func TestDeliveryReceiptBoundAndIdentity(t *testing.T) {
	t.Run("full", func(t *testing.T) {
		f := deliveryUnder(t)
		for i := range MaxAttempts {
			f.receipts[strconv.Itoa(i)] = &Receipt{}
		}
		if _, err := f.apply("one"); !errors.Is(err, ErrCapacity) || f.store.snapshot.Pending == nil {
			t.Fatal(err)
		}
	})
	t.Run("crossed", func(t *testing.T) {
		f := deliveryUnder(t)
		out, err := f.apply("one")
		if err != nil {
			t.Fatal(err)
		}
		f.receipts[out.Offer.ReceiptID] = &Receipt{}
		if _, err := f.observe(out.Offer.Pending); !errors.Is(err, ErrInvalid) {
			t.Fatal(err)
		}
	})
	for name, refusal := range map[string]error{"unminted": errors.New("no entropy"), "empty": nil} {
		t.Run(name, func(t *testing.T) {
			f := deliveryUnder(t)
			f.mint = func() (string, error) { return "", refusal }
			if _, err := f.apply("one"); !errors.Is(err, ErrFenced) || len(f.receipts) != 0 {
				t.Fatal(err)
			}
		})
	}
	t.Run("collision", func(t *testing.T) {
		f := deliveryUnder(t)
		held := &Receipt{}
		f.receipts["receipt-1"] = held
		if _, err := f.apply("one"); !errors.Is(err, ErrFenced) || f.receipts["receipt-1"] != held {
			t.Fatal(err)
		}
	})
}

func TestDeliveryReservationRefusesCrossedSelection(t *testing.T) {
	f := deliveryUnder(t)
	f.publications[fixtureID("one")] = applyCommand("one").Publication
	f.outcomes.executeHook = nil
	port := reservation{f.Delivery}
	exact := Selection{OperationID: fixtureID("one"), ProfileID: f.identity.ProfileID, OwnerID: f.identity.OwnerID, ComputerID: f.identity.ComputerID, ComputerGeneration: 7}
	for name, change := range map[string]func(*Selection){
		"operation":  func(v *Selection) { v.OperationID = "unpublished" },
		"generation": func(v *Selection) { v.ComputerGeneration = 4 },
		"profile":    func(v *Selection) { v.ProfileID = "other" },
		"owner":      func(v *Selection) { v.OwnerID = "other" },
		"computer":   func(v *Selection) { v.ComputerID = "other" },
	} {
		crossed := exact
		change(&crossed)
		if _, err := port.Execute(context.Background(), crossed, EditInput{}); !errors.Is(err, ErrInvalid) {
			t.Fatal("execute", name, err)
		}
		// Observation needs no live publication or current generation.
		if name == "operation" || name == "generation" {
			continue
		}
		if _, err := port.Observe(context.Background(), crossed, Observation{}); !errors.Is(err, ErrInvalid) {
			t.Fatal("observe", name, err)
		}
	}
	if f.outcomes.executes != 0 || f.outcomes.observes != 0 {
		t.Fatal("crossed selection reached the owner")
	}
}

// A record that is no longer valid when the edit begins is no failed read: only
// the answer of a failed one says that nothing was saved or sent.
func TestDeliveryTellsAnInvalidRecordFromAFailedRead(t *testing.T) {
	f := deliveryUnder(t)
	var err error
	if f.Delivery, err = NewDelivery(f.dependencies); err != nil {
		t.Fatal(err)
	}
	f.store.loadHook = func(context.Context) {
		if f.store.loads == 2 {
			f.store.snapshot.Current.Generation = 0
		}
	}
	var unread *Unread
	if _, err := f.apply("one"); !errors.Is(err, ErrInvalid) || errors.As(err, &unread) || f.store.saves != 0 || f.outcomes.executes != 0 {
		t.Fatal(err, f.store.saves, f.outcomes.executes)
	}
}

// secondDown fails the second read of the store, the one the retained pending is
// reconciled over, once.
type secondDown struct {
	*memoryStore
	lost error
}

func (s secondDown) Load(ctx context.Context) (Snapshot, error) {
	if s.loads == 1 {
		s.loads++
		return Snapshot{}, s.lost
	}
	return s.memoryStore.Load(ctx)
}

// cutObservation ends the request while the pending edit is observed, once.
type cutObservation struct {
	*outcomePort
	cancel *context.CancelFunc
}

func (o cutObservation) Observe(ctx context.Context, selected Selection, request Observation) (*Outcome, error) {
	if cancel := *o.cancel; cancel != nil {
		(*o.cancel)()
		*o.cancel = nil
		return nil, ctx.Err()
	}
	return o.outcomePort.Observe(ctx, selected, request)
}

// The retained pending is read again and observed before the owner is composed.
// A read that failed or was cut off there leaves nothing behind either.
func TestDeliveryReadsAgainAfterAFailedReconciliation(t *testing.T) {
	lost := errors.New("lost load")
	for name, row := range map[string]struct {
		fail func(f *deliveryUnderTest, cancel context.CancelFunc)
		want error
	}{
		"the second load fails": {func(f *deliveryUnderTest, _ context.CancelFunc) {
			f.dependencies.Store = secondDown{f.store, lost}
		}, lost},
		"the request ends in the second load": {func(f *deliveryUnderTest, cancel context.CancelFunc) {
			f.store.loadHook = func(context.Context) {
				if f.store.loads == 2 {
					cancel()
				}
			}
		}, context.Canceled},
		"the request ends in the observation": {func(f *deliveryUnderTest, cancel context.CancelFunc) {
			f.dependencies.Outcomes = cutObservation{f.outcomes, &cancel}
		}, context.Canceled},
	} {
		// under is the owner after one Apply failed there.
		under := func(t *testing.T) (*deliveryUnderTest, Pending) {
			t.Helper()
			f := deliveryUnder(t)
			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)
			pending := retained(f.identity)
			f.store.snapshot.Pending = &pending
			f.outcomes.out = completed(pending)
			row.fail(f, cancel)
			var err error
			if f.Delivery, err = NewDelivery(f.dependencies); err != nil {
				t.Fatal(err)
			}
			var unread *Unread
			if _, err := f.Apply(ctx, applyCommand("one")); !errors.As(err, &unread) || !errors.Is(err, row.want) {
				t.Fatal("apply:", err)
			}
			if f.store.saves != 0 || f.outcomes.executes != 0 || len(f.publications) != 0 {
				t.Fatal("the failure had an effect", f.store.saves, f.outcomes.executes)
			}
			return f, pending
		}
		t.Run(name, func(t *testing.T) {
			f, pending := under(t)
			out, err := f.observe(pending)
			if err != nil || out.Offer.ReceiptID == "" {
				t.Fatal("the pending edit:", out, err)
			}
			if err := f.ack(out.Offer.ReceiptID, pending); err != nil {
				t.Fatal(err)
			}
			if _, err := f.apply("one"); err != nil || f.outcomes.executes != 1 {
				t.Fatal("the next edit:", err, f.outcomes.executes)
			}
		})
		// Retirement reads the record again and judges what it finds there.
		t.Run(name+", then retirement", func(t *testing.T) {
			f, pending := under(t)
			f.outcomes.out = unknownResult(pending)
			if err := f.freeze(); !errors.Is(err, ErrEffectUnsettled) {
				t.Fatal(err)
			}
		})
	}
}
