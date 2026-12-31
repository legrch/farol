package delivery

import (
	"context"
	"errors"
	"strconv"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/delivery"
)

// The same pure storage and outcome fixtures as the tests of the owner of the attempts; no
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

func (s deliveryLost) Load(context.Context) (delivery.Snapshot, error) {
	s.loads++
	return delivery.Snapshot{}, s.err
}

type deliveryUnderTest struct {
	*Capability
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
	f := &deliveryUnderTest{store: &memoryStore{snapshot: delivery.Snapshot{Revision: 10, Current: identity, Folders: approved()}}, outcomes: &outcomePort{}, gate: &heldGate{}, service: &heldGate{}, identity: identity}
	f.mint = func() (string, error) { f.minted++; return "receipt-" + strconv.Itoa(f.minted), nil }
	f.outcomes.executeHook = func() { f.outcomes.out = completed(*f.store.snapshot.Pending) }
	f.dependencies = DeliveryDependencies{Identity: Identity{ProfileID: identity.ProfileID, OwnerID: identity.OwnerID, ComputerID: identity.ComputerID},
		Gate: f.gate, ServiceGate: f.service, Store: f.store, Outcomes: f.outcomes, Clock: fixedClock{}, NewID: func() (string, error) { return f.mint() }}
	var err error
	if f.Capability, err = New(f.dependencies); err != nil {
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
	return ApplyCommand{OperationID: fixtureID(id), Publication: wire.Publication{Fence: "2", StoreRevision: "3", SettingsRevision: "4", Generation: "7", ApprovalDigest: "digest", PublishOperationID: "publish"},
		WorkspaceID: request().WorkspaceID, Operation: request().Operation}
}
func retained(s Identity) Pending {
	r := request()
	return Pending{Backend: "go-owner-v2", OperationID: fixtureID("retained"), ProfileID: s.ProfileID, WorkspaceID: r.WorkspaceID, RelativePath: r.Operation.RelativePath, ComputerGeneration: 3, BeforeSHA256: r.Operation.ExpectedSHA256, SubmittedAt: "2026-10-04T00:00:00.123456789Z"}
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
		if owner, err := New(d); owner != nil || !errors.Is(err, errInvalid) {
			t.Fatal(name, owner, err)
		}
	}
	var absent *Capability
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
		"profile":  {func(f *deliveryUnderTest) { f.store.snapshot.Current.ProfileID = fixtureID("other") }, errFenced},
		"owner":    {func(f *deliveryUnderTest) { f.store.snapshot.Current.OwnerID = "other" }, errFenced},
		"computer": {func(f *deliveryUnderTest) { f.store.snapshot.Current.ComputerID = fixtureID("other") }, errFenced},
		"identity": {func(f *deliveryUnderTest) { f.store.snapshot.Current.Generation = 0 }, errInvalid},
		"retained-pending": {func(f *deliveryUnderTest) {
			pending := retained(f.identity)
			pending.Backend = "legacy"
			f.store.snapshot.Pending = &pending
		}, errInvalid},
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
		}, errConflict},
		"an observation of another edit": {func(f *deliveryUnderTest) {
			pending := retained(f.identity)
			f.store.snapshot.Pending = &pending
			other := pending
			other.OperationID = fixtureID("other")
			f.outcomes.out = completed(other)
		}, errInvalid},
	} {
		t.Run(name, func(t *testing.T) {
			f := deliveryUnder(t)
			attempt.change(f)
			var err error
			if f.Capability, err = New(f.dependencies); err != nil || f.store.loads != 0 {
				t.Fatal("construction read storage", err)
			}
			var unread *unread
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

func (s deliveryDown) Load(ctx context.Context) (delivery.Snapshot, error) {
	if *s.err != nil {
		s.loads++
		return delivery.Snapshot{}, *s.err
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
	if f.Capability, err = New(f.dependencies); err != nil {
		t.Fatal(err)
	}
	pending := retained(f.identity)
	f.store.snapshot.Pending = &pending
	f.outcomes.out = completed(pending)
	var unread *unread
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

func (s deliveryCut) Load(ctx context.Context) (delivery.Snapshot, error) {
	s.cancel()
	if err := ctx.Err(); err != nil {
		return delivery.Snapshot{}, err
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
	if f.Capability, err = New(f.dependencies); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Apply(ctx, applyCommand("one")); !errors.Is(err, context.Canceled) || f.store.saves != 0 || f.outcomes.executes != 0 {
		t.Fatal("cancelled:", err, f.store.saves, f.outcomes.executes)
	}
	if _, err := f.apply("one"); err != nil || f.outcomes.executes != 1 {
		t.Fatal("the next request:", err, f.outcomes.executes)
	}
}

func TestDeliveryReservationRefusesCrossedSelection(t *testing.T) {
	f := deliveryUnder(t)
	f.publications[fixtureID("one")] = applyCommand("one").Publication
	f.outcomes.executeHook = nil
	port := reservation{f.Capability}
	exact := capability.EditSelection{OperationID: fixtureID("one"), ProfileID: f.identity.ProfileID, OwnerID: f.identity.OwnerID, ComputerID: f.identity.ComputerID, ComputerGeneration: 7}
	for name, change := range map[string]func(*capability.EditSelection){
		"operation":  func(v *capability.EditSelection) { v.OperationID = "unpublished" },
		"generation": func(v *capability.EditSelection) { v.ComputerGeneration = 4 },
		"profile":    func(v *capability.EditSelection) { v.ProfileID = "other" },
		"owner":      func(v *capability.EditSelection) { v.OwnerID = "other" },
		"computer":   func(v *capability.EditSelection) { v.ComputerID = "other" },
	} {
		crossed := exact
		change(&crossed)
		if _, err := port.Execute(context.Background(), crossed, capability.EditInput{}); !errors.Is(err, errInvalid) {
			t.Fatal("execute", name, err)
		}
		// Observation needs no live publication or current generation.
		if name == "operation" || name == "generation" {
			continue
		}
		if _, err := port.Observe(context.Background(), crossed, capability.EditObservation{}); !errors.Is(err, errInvalid) {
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
	if f.Capability, err = New(f.dependencies); err != nil {
		t.Fatal(err)
	}
	f.store.loadHook = func(context.Context) {
		if f.store.loads == 2 {
			f.store.snapshot.Current.Generation = 0
		}
	}
	var unread *unread
	if _, err := f.apply("one"); !errors.Is(err, errInvalid) || errors.As(err, &unread) || f.store.saves != 0 || f.outcomes.executes != 0 {
		t.Fatal(err, f.store.saves, f.outcomes.executes)
	}
}

// secondDown fails the second read of the store, the one the retained pending is
// reconciled over, once.
type secondDown struct {
	*memoryStore
	lost error
}

func (s secondDown) Load(ctx context.Context) (delivery.Snapshot, error) {
	if s.loads == 1 {
		s.loads++
		return delivery.Snapshot{}, s.lost
	}
	return s.memoryStore.Load(ctx)
}

// cutObservation ends the request while the pending edit is observed, once.
type cutObservation struct {
	*outcomePort
	cancel *context.CancelFunc
}

func (o cutObservation) Observe(ctx context.Context, selected capability.EditSelection, request capability.EditObservation) (*Outcome, error) {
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
			if f.Capability, err = New(f.dependencies); err != nil {
				t.Fatal(err)
			}
			var unread *unread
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
			f.outcomes.out = pending.Unknown()
			if err := f.freeze(); !errors.Is(err, errEffectUnsettled) {
				t.Fatal(err)
			}
		})
	}
}
