package delivery

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	settingscap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/settings"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	foldersvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/tests/support/settingsfixture"
)

// The same pure storage and outcome fixtures as the tests of the owner of the attempts; no
// filesystem, transport or native evidence is claimed.
type heldGate struct {
	held bool
}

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

func (s deliveryLost) LoadDelivery(context.Context) (delivery.Snapshot, error) {
	s.loads++
	return delivery.Snapshot{}, s.err
}

type deliveryUnderTest struct {
	*Capability
	store    *memoryStore
	outcomes *outcomePort

	gate         *heldGate
	identity     delivery.Identity
	minted       int
	mint         func() (string, error)
	dependencies DeliveryDeps
}

func deliveryUnder(t *testing.T) *deliveryUnderTest {
	t.Helper()
	named := delivery.Identity{
		ProfileID:  fixtureID("profile"),
		OwnerID:    "owner",
		ComputerID: fixtureID("computer"),
		Generation: 7,
	}
	f := &deliveryUnderTest{
		store: &memoryStore{snapshot: delivery.Snapshot{
			Revision: 10,
			Current:  named,
			Folders:  approved(),
		}},
		outcomes: &outcomePort{},
		gate:     &heldGate{},
		identity: named,
	}

	f.mint = func() (string, error) { f.minted++; return "receipt-" + strconv.Itoa(f.minted), nil }
	f.dependencies = DeliveryDeps{
		Identity: delivery.Identity{
			ProfileID:  named.ProfileID,
			OwnerID:    named.OwnerID,
			ComputerID: named.ComputerID,
		},
		Gate:     f.gate,
		Store:    f.store,
		Outcomes: f.outcomes,
		IDs:      receiptIDs(func() (string, error) { return f.mint() }),
	}
	var err error
	if f.Capability, err = New(f.dependencies); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *deliveryUnderTest) freeze() error { return f.FreezeForRetirement(context.Background()) }

func (f *deliveryUnderTest) observe(p delivery.Pending) (*capabilityport.FolderOffer, error) {
	return f.Observe(context.Background(), p)
}

func (f *deliveryUnderTest) ack(id string, p delivery.Pending) error {
	return f.Acknowledge(context.Background(), capabilityport.FolderReceipt{
		ID:      id,
		Pending: p,
	})
}

// pendingOf is the pending edit as the folder commands name it.
func pendingOf(p delivery.Pending) delivery.Pending { return shown(p, "", nil, 0).Receipt.Pending }

func retained(s delivery.Identity) delivery.Pending {

	return delivery.Pending{
		Backend:            "go-owner-v2",
		OperationID:        fixtureID("retained"),
		ProfileID:          s.ProfileID,
		WorkspaceID:        fixtureID("workspace"),
		RelativePath:       "file.txt",
		ComputerGeneration: 3,
		BeforeSHA256:       strings.Repeat("a", 64),
		SubmittedAt:        "2026-10-04T00:00:00.123456789Z",
	}
}

// Storage and outcomes run with the delivery gate held.
func TestDeliveryHoldsItsOwnGateAroundThePorts(t *testing.T) {
	f := deliveryUnder(t)
	calls := 0
	f.store.loadHook = func(context.Context) {
		calls++
		if !f.gate.held {
			t.Error("storage read outside the delivery gate")
		}
	}
	pending := retained(f.identity)
	f.store.snapshot.Pending = &pending
	f.outcomes.out = completed(pending)
	if _, err := f.observe(pendingOf(pending)); err != nil || calls == 0 || f.gate.held {
		t.Fatal(calls, err)
	}
}

func TestDeliveryRefusesIncompleteDependencies(t *testing.T) {
	complete := deliveryUnder(t).dependencies
	for name, drop := range map[string]func(*DeliveryDeps){
		"gate":     func(d *DeliveryDeps) { d.Gate = nil },
		"store":    func(d *DeliveryDeps) { d.Store = nil },
		"outcomes": func(d *DeliveryDeps) { d.Outcomes = nil },
		"ids":      func(d *DeliveryDeps) { d.IDs = nil },
	} {
		d := complete
		drop(&d)
		if owner, err := New(d); owner != nil || !errors.Is(err, errInvalid) {
			t.Fatal(name, owner, err)
		}
	}
	var absent *Capability
	if err := absent.FreezeForRetirement(context.Background()); err != nil {
		t.Fatal(err)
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
			if _, err := f.observe(pendingOf(retained(f.identity))); !errors.Is(err, attempt.want) {
				t.Fatalf("first: %v", err)
			}
			loads := f.store.loads
			if _, err := f.observe(pendingOf(retained(f.identity))); !errors.Is(err, attempt.want) {
				t.Fatalf("second: %v", err)
			}
			if _, err := f.observe(pendingOf(retained(f.identity))); !errors.Is(err, attempt.want) {
				t.Fatalf("observe: %v", err)
			}
			if err := f.freeze(); !errors.Is(err, attempt.want) {
				t.Fatalf("freeze: %v", err)
			}
			if f.store.loads != loads || f.store.saves != 0 {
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

func (s deliveryDown) LoadDelivery(ctx context.Context) (delivery.Snapshot, error) {
	if *s.err != nil {
		s.loads++
		return delivery.Snapshot{}, *s.err
	}
	return s.memoryStore.LoadDelivery(ctx)
}

// A failed load affects only the current observation.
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
	if _, err := f.observe(pendingOf(pending)); err != lost {
		t.Fatal("observe:", err)
	}
	if f.store.loads != 1 || f.store.saves != 0 {
		t.Fatal("a failed load had an effect", f.store.loads, f.store.saves)
	}
	down = nil
	out, err := f.observe(pendingOf(pending))
	if err != nil || out.Receipt.ID == "" {
		t.Fatal("the pending edit:", out, err)
	}
	if err := f.ack(out.Receipt.ID, pendingOf(pending)); err != nil {
		t.Fatal(err)
	}
}

type deliveryCut struct {
	*memoryStore
	cancel context.CancelFunc
}

func (s deliveryCut) LoadDelivery(ctx context.Context) (delivery.Snapshot, error) {
	s.cancel()
	if err := ctx.Err(); err != nil {
		return delivery.Snapshot{}, err
	}
	return s.memoryStore.LoadDelivery(ctx)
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
	if _, err := f.Observe(ctx, pendingOf(retained(f.identity))); !errors.Is(err, context.Canceled) || f.store.saves != 0 {
		t.Fatal("cancelled:", err, f.store.saves)
	}
	pending := retained(f.identity)
	f.store.snapshot.Pending = &pending
	f.outcomes.out = completed(pending)
	if _, err := f.observe(pending); err != nil {
		t.Fatal("the next request:", err)
	}
}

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
	if _, err := f.observe(pendingOf(retained(f.identity))); !errors.Is(err, errInvalid) || f.store.saves != 0 {
		t.Fatal(err, f.store.saves)
	}
}

// secondDown fails the second read of the store, the one the retained pending is
// reconciled over, once.
type secondDown struct {
	*memoryStore
	lost error
}

func (s secondDown) LoadDelivery(ctx context.Context) (delivery.Snapshot, error) {
	if s.loads == 1 {
		s.loads++
		return delivery.Snapshot{}, s.lost
	}
	return s.memoryStore.LoadDelivery(ctx)
}

// cutObservation ends the request while the pending edit is observed, once.
type cutObservation struct {
	*outcomePort
	cancel *context.CancelFunc
}

func (o cutObservation) Observe(ctx context.Context, params capabilityport.SettingsEditsObserveParams) (*mutation.Outcome, error) {
	if cancel := *o.cancel; cancel != nil {
		(*o.cancel)()
		*o.cancel = nil
		return nil, ctx.Err()
	}
	return o.outcomePort.Observe(ctx, capabilityport.SettingsEditsObserveParams{
		Selected:    params.Selected,
		Observation: params.Observation,
	})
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
		// under is the owner after one observation failed there.
		under := func(t *testing.T) (*deliveryUnderTest, delivery.Pending) {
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
			if _, err := f.Observe(ctx, pendingOf(retained(f.identity))); !errors.Is(err, row.want) {
				t.Fatal("apply:", err)
			}
			if f.store.saves != 0 {
				t.Fatal("the failure had an effect", f.store.saves)
			}
			return f, pending
		}
		t.Run(name, func(t *testing.T) {
			f, pending := under(t)
			out, err := f.observe(pendingOf(pending))
			if err != nil || out.Receipt.ID == "" {
				t.Fatal("the pending edit:", out, err)
			}
			if err := f.ack(out.Receipt.ID, pendingOf(pending)); err != nil {
				t.Fatal(err)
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

const (
	profile  = "00000000-0000-4000-8000-0000000000dd"
	computer = "00000000-0000-4000-8000-0000000000cc"
	edited   = "00000000-0000-4000-8000-0000000000ee"
)

const folderA = "00000000-0000-4000-8000-000000000001"

// memory is the settings file in memory.
type memory struct {
	saved  *document.Object
	writes int
}

func (m *memory) LoadDocument() (*document.Object, error) { return m.saved, nil }

func (m *memory) SaveDocument(p repoport.SaveDocumentParams) (bool, error) {
	for _, check := range []func() error{p.Fence.BeforeWrite, p.Fence.BeforePublication} {
		if check != nil {
			if err := check(); err != nil {
				return false, err
			}
		}
	}
	m.saved, m.writes = p.Document, m.writes+1
	return true, nil
}

func (m *memory) ReplaceDocument(repoport.ReplaceDocumentParams) repoport.DocumentWrite {
	return repoport.DocumentWrite{Written: document.NotWritten}
}

func (m *memory) FenceDocument() {}

func (m *memory) CheckRoom() error { return nil }

// records is the folders' record over the owner of one document of the recorded rows.
func records(t *testing.T, name string) (*settingscap.Capability, *memory) {
	t.Helper()
	raw, err := os.ReadFile("../../../../../../../tests/fixtures/folder-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var table struct {
		Cases []struct {
			Name     string
			Document string
		}
	}
	if err := json.Unmarshal(raw, &table); err != nil {
		t.Fatal(err)
	}
	file := &memory{}
	for _, one := range table.Cases {
		if one.Name == "document:"+name {
			value, err := document.Decode([]byte(one.Document))
			if err != nil {
				t.Fatal(err)
			}
			file.saved, _ = value.(*document.Object)
		}
	}
	owner := settingscap.New(settingsfixture.Complete(settingscap.Deps{
		Documents: file,
		IDs:       folderIDs(func() string { return folderA }),
	}))
	out := owner
	if out.Current(context.Background()) != nil {
		t.Fatal("nothing is shown before the owner read the file")
	}
	owner.Initialize(context.Background(), false)
	return out, file
}

type noon struct{}

func (noon) Now() time.Time { return time.UnixMilli(1791100800000) }

// pended is the delivery owner's store and outcomes in memory.
type pended struct {
	snapshot delivery.Snapshot
	out      *mutation.Outcome
	// unread fails every read of the store while it is set.
	unread error
	// loading, and saving run inside the call of that name.
	loading func(context.Context)
	saving  func(context.Context)
}

func during(ctx context.Context, hook func(context.Context)) {
	if hook != nil {
		hook(ctx)
	}
}

func (*pended) Execute(context.Context, capabilityport.SettingsEditsExecuteParams) (*mutation.Outcome, error) {
	panic("observing a saved edit must never execute it")
}

func (p *pended) LoadDelivery(ctx context.Context) (delivery.Snapshot, error) {
	during(ctx, p.loading)
	if p.unread != nil {
		return delivery.Snapshot{}, p.unread
	}
	return p.snapshot, ctx.Err()
}

func (p *pended) SaveDelivery(ctx context.Context, c delivery.Change) (delivery.Saved, error) {
	defer during(ctx, p.saving)
	p.snapshot.Revision++
	p.snapshot.Pending = c.Next
	p.snapshot.VerificationInvalidated = p.snapshot.VerificationInvalidated || c.InvalidateVerification
	if c.InvalidateVerification {
		p.snapshot.Checked = ""
	}
	readback := p.snapshot
	return delivery.Saved{
		Written:  document.Committed,
		Readback: &readback,
	}, nil
}

func (p *pended) Observe(context.Context, capabilityport.SettingsEditsObserveParams) (*mutation.Outcome, error) {
	return p.out, nil
}

func edits(t *testing.T) (*Capability, *pended) {
	t.Helper()
	port := &pended{snapshot: delivery.Snapshot{
		Revision: 1,
		Folders:  map[string]string{folderA: ""},
		Current: delivery.Identity{
			ProfileID:  profile,
			OwnerID:    "owner",
			ComputerID: computer,
			Generation: 7,
		},
	}}
	made := 0
	owner, err := New(DeliveryDeps{
		Identity: delivery.Identity{
			ProfileID:  profile,
			OwnerID:    "owner",
			ComputerID: computer,
		},
		Gate:     &sync.Mutex{},
		Store:    port,
		Outcomes: port,
		IDs:      receiptIDs(func() (string, error) { made++; return "receipt-" + strconv.Itoa(made), nil }),
	})
	if err != nil {
		t.Fatal(err)
	}
	return owner, port
}

func commands(t *testing.T, documentText string) (*foldersvc.Service, capabilityport.FolderRecords, *Capability, *pended) {
	t.Helper()
	kept, _ := records(t, documentText)
	adapter, port := edits(t)
	read, err := settings.Read(kept.Current(context.Background()))
	if err != nil {
		t.Fatal(err)
	}
	port.snapshot.Current.Generation = read.Computer.Generation
	owner := foldersvc.New(foldersvc.Deps{
		Deadlines: systemclock.System{},
		Records:   kept,
		Edits:     adapter,
	})
	return owner, kept, adapter, port
}

func answered(t *testing.T, label string, got connector.Outcome, status connector.RecordStatus, code string) {
	t.Helper()
	if got.Status != status || got.Code != code {
		t.Error(label, "answered", got.Status, got.Code)
	}
}

func TestEditsAreComposedOnlyOfEveryPart(t *testing.T) {
	ctx := context.Background()
	composed, store := edits(t)
	if composed.Ready(ctx) != nil || composed.dependencies.Store != repoport.Deliveries(store) {
		t.Fatal(composed)
	}
	for name, drop := range map[string]func(*DeliveryDeps){
		"no record": func(d *DeliveryDeps) { d.Store = nil },
	} {
		d := composed.dependencies
		drop(&d)
		if made, err := New(d); made != nil || !errors.Is(err, errInvalid) {
			t.Error(name, made, err)
		}
	}
}

func (f *deliveryUnderTest) savedOffer() (*capabilityport.FolderOffer, error) {
	pending := retained(f.identity)
	f.store.snapshot.Pending = &pending
	f.outcomes.out = completed(pending)
	return f.observe(pending)
}

type folderIDs func() string

func (f folderIDs) NewID() string {
	return f()
}

type receiptIDs func() (string, error)

func (f receiptIDs) NewID() (string, error) { return f() }
