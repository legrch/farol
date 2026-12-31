package delivery

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	foldercap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/folder"
	settingscap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	foldersvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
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
	store        *memoryStore
	outcomes     *outcomePort
	publication  *looks
	gate         *heldGate
	identity     delivery.Identity
	minted       int
	mint         func() (string, error)
	dependencies DeliveryDeps
}

func deliveryUnder(t *testing.T) *deliveryUnderTest {
	t.Helper()
	named := delivery.Identity{ProfileID: fixtureID("profile"), OwnerID: "owner", ComputerID: fixtureID("computer"), Generation: 7}
	f := &deliveryUnderTest{store: &memoryStore{snapshot: delivery.Snapshot{Revision: 10, Current: named, Folders: approved()}}, outcomes: &outcomePort{}, gate: &heldGate{}, identity: named}
	f.publication = &looks{func(context.Context, uint64) (identity.Publication, error) { return published(), nil }}
	f.mint = func() (string, error) { f.minted++; return "receipt-" + strconv.Itoa(f.minted), nil }
	f.outcomes.executeHook = func() { f.outcomes.out = completed(*f.store.snapshot.Pending) }
	f.dependencies = DeliveryDeps{Identity: delivery.Identity{ProfileID: named.ProfileID, OwnerID: named.OwnerID, ComputerID: named.ComputerID},
		Gate: f.gate, Store: f.store, Outcomes: f.outcomes, Publication: f.publication, Clock: fixedClock{}, NewID: func() (string, error) { return f.mint() }}
	var err error
	if f.Capability, err = New(f.dependencies); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *deliveryUnderTest) freeze() error { return f.FreezeForRetirement(context.Background()) }

func (f *deliveryUnderTest) apply(id string) (*capability.FolderOffer, error) {
	return f.Apply(context.Background(), folderEdit(id))
}

func (f *deliveryUnderTest) observe(p delivery.Pending) (*capability.FolderOffer, error) {
	return f.Observe(context.Background(), p)
}

func (f *deliveryUnderTest) ack(id string, p delivery.Pending) error {
	return f.Acknowledge(context.Background(), capability.FolderReceipt{ID: id, Pending: p})
}

// published is the publication in force for the edits of these tests.
func published() identity.Publication {
	return identity.Publication{Fence: "2", StoreRevision: "3", SettingsRevision: "4", Generation: "7", ApprovalDigest: "digest", PublishOperationID: "publish"}
}

func folderEdit(id string) capability.FolderEdit {
	r := request()
	return capability.FolderEdit{OperationID: fixtureID(id), Generation: 7, WorkspaceID: r.WorkspaceID, RelativePath: r.Operation.RelativePath,
		BeforeSHA256: r.Operation.ExpectedSHA256, OldText: r.Operation.Edits[0].OldText, NewText: r.Operation.Edits[0].NewText}
}

// pendingOf is the pending edit as the folder commands name it.
func pendingOf(p delivery.Pending) delivery.Pending { return shown(p, "", nil, 0).Receipt.Pending }

func retained(s delivery.Identity) delivery.Pending {
	r := request()
	return delivery.Pending{Backend: "go-owner-v2", OperationID: fixtureID("retained"), ProfileID: s.ProfileID, WorkspaceID: r.WorkspaceID, RelativePath: r.Operation.RelativePath, ComputerGeneration: 3, BeforeSHA256: r.Operation.ExpectedSHA256, SubmittedAt: "2026-10-04T00:00:00.123456789Z"}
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
	dispatch := f.outcomes.executeHook
	f.outcomes.executeHook = func() {
		if !f.gate.held {
			t.Error("dispatch outside its gate")
		}
		dispatch()
	}
	if _, err := f.apply("one"); err != nil || calls == 0 || f.gate.held {
		t.Fatal(calls, err)
	}
}

func TestDeliveryRefusesIncompleteDependencies(t *testing.T) {
	complete := deliveryUnder(t).dependencies
	for name, drop := range map[string]func(*DeliveryDeps){
		"gate": func(d *DeliveryDeps) { d.Gate = nil }, "publication": func(d *DeliveryDeps) { d.Publication = nil },
		"store": func(d *DeliveryDeps) { d.Store = nil }, "outcomes": func(d *DeliveryDeps) { d.Outcomes = nil },
		"clock": func(d *DeliveryDeps) { d.Clock = nil }, "ids": func(d *DeliveryDeps) { d.NewID = nil },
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
			var unread *unread
			if _, err := f.apply("one"); !errors.Is(err, attempt.want) || errors.As(err, &unread) {
				t.Fatalf("first: %v", err)
			}
			loads := f.store.loads
			if _, err := f.apply("one"); !errors.Is(err, attempt.want) {
				t.Fatalf("second: %v", err)
			}
			if _, err := f.observe(pendingOf(retained(f.identity))); !errors.Is(err, attempt.want) {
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
	if _, err := f.apply("one"); !errors.As(err, &unread) || !errors.Is(err, lost) || unread.Error() != lost.Error() || !errors.Is(err, capability.EditUnsent) {
		t.Fatal("apply:", err)
	}
	if _, err := f.observe(pendingOf(pending)); err != lost {
		t.Fatal("observe:", err)
	}
	if f.store.loads != 2 || f.store.saves != 0 || f.outcomes.executes != 0 || len(f.publications) != 0 {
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
	if _, err := f.Apply(ctx, folderEdit("one")); !errors.Is(err, context.Canceled) || f.store.saves != 0 || f.outcomes.executes != 0 {
		t.Fatal("cancelled:", err, f.store.saves, f.outcomes.executes)
	}
	if _, err := f.apply("one"); err != nil || f.outcomes.executes != 1 {
		t.Fatal("the next request:", err, f.outcomes.executes)
	}
}

// Only a publication whose generation is the edit's in canonical decimal
// dispatches it, and only this identity is begun or observed.
func TestDeliveryReservationRefusesCrossedSelection(t *testing.T) {
	f := deliveryUnder(t)
	f.publication.look = func(context.Context, uint64) (identity.Publication, error) {
		found := published()
		found.Generation = "07"
		return found, nil
	}
	out, err := f.apply("one")
	if err != nil || out.Phase != "outcome_unknown" || out.Retention != "memory_only" || f.outcomes.executes != 0 {
		t.Fatal("a publication of another generation dispatched", out, err)
	}
	s, store, o := setup(t)
	p := begin(t, s, "op")
	got, err := s.execute(context.Background(), p, identity.Publication{Generation: "4"})
	if err != nil || !reflect.DeepEqual(got, p.Binding().Unknown()) || o.executes != 0 {
		t.Fatal("execute generation", got, err)
	}
	store.snapshot.Pending = nil
	for name, change := range map[string]func(*mutation.SettingsSelection){
		"profile":  func(v *mutation.SettingsSelection) { v.ProfileID = "other" },
		"owner":    func(v *mutation.SettingsSelection) { v.OwnerID = "other" },
		"computer": func(v *mutation.SettingsSelection) { v.ComputerID = "other" },
	} {
		crossed := selected(s, "next")
		change(&crossed)
		if _, err := s.begin(context.Background(), crossed, request()); !errors.Is(err, errInvalid) {
			t.Fatal("execute", name, err)
		}
	}
	foreign := p.Binding()
	foreign.ProfileID = fixtureID("other")
	if _, err := s.observe(context.Background(), foreign); !errors.Is(err, errInvalid) {
		t.Fatal("observe", err)
	}
	if o.executes != 0 || o.observes != 0 {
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

func (o cutObservation) Observe(ctx context.Context, selected mutation.SettingsSelection, request capability.EditObservation) (*mutation.Outcome, error) {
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
			var unread *unread
			if _, err := f.Apply(ctx, folderEdit("one")); !errors.As(err, &unread) || !errors.Is(err, row.want) {
				t.Fatal("apply:", err)
			}
			if f.store.saves != 0 || f.outcomes.executes != 0 || len(f.publications) != 0 {
				t.Fatal("the failure had an effect", f.store.saves, f.outcomes.executes)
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

func (m *memory) Load() (*document.Object, error) { return m.saved, nil }

func (m *memory) Save(p repo.SaveParams) (bool, error) {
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

func (m *memory) SaveConditional(repo.SaveConditionalParams) repo.DocumentWrite {
	return repo.DocumentWrite{Publication: settings.DocumentNotWritten}
}

func (m *memory) Fence() {}

func (m *memory) Room() error { return nil }

// records is the folders' record over the owner of one document of the recorded rows.
func records(t *testing.T, name string) (*settingscap.Capability, *memory) {
	t.Helper()
	raw, err := os.ReadFile("../../../../../../../tests/fixtures/folder-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var table struct {
		Cases []struct{ Name, Document string }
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
	owner := settingscap.New(settingscap.Deps{Documents: file, NewID: func() string { return folderA }})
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
	sent     []capability.EditInput
	// unread fails every read of the store while it is set.
	unread error
	// loading, saving and executing run inside the call of that name.
	loading, saving, executing func(context.Context)
}

func during(ctx context.Context, hook func(context.Context)) {
	if hook != nil {
		hook(ctx)
	}
}

func (p *pended) Load(ctx context.Context) (delivery.Snapshot, error) {
	during(ctx, p.loading)
	if p.unread != nil {
		return delivery.Snapshot{}, p.unread
	}
	return p.snapshot, ctx.Err()
}

func (p *pended) CompareAndSet(ctx context.Context, c delivery.Change) (delivery.Saved, error) {
	defer during(ctx, p.saving)
	p.snapshot.Revision++
	p.snapshot.Pending = c.Next
	p.snapshot.VerificationInvalidated = p.snapshot.VerificationInvalidated || c.InvalidateVerification
	if c.InvalidateVerification {
		p.snapshot.Checked = ""
	}
	readback := p.snapshot
	return delivery.Saved{Publication: delivery.Committed, Readback: &readback}, nil
}

func (p *pended) Execute(ctx context.Context, s mutation.SettingsSelection, r capability.EditInput) (*mutation.Outcome, error) {
	p.sent = append(p.sent, r)
	defer during(ctx, p.executing)
	before := r.Operation.ExpectedSHA256
	p.out = &mutation.Outcome{OperationID: s.OperationID, WorkspaceID: r.WorkspaceID, ComputerGeneration: s.ComputerGeneration,
		Phase: "completed", Publication: "durable", Receipt: &mutation.Receipt{Operation: "edit",
			RelativePath: r.Operation.RelativePath, Bytes: 12, Replacements: 1, BeforeSHA256: &before, AfterSHA256: strings.Repeat("b", 64)}}
	return p.out, nil
}

func (p *pended) Observe(context.Context, mutation.SettingsSelection, capability.EditObservation) (*mutation.Outcome, error) {
	return p.out, nil
}

// looks is what the delivery asks of the publication: a look, answered by the
// function of the moment.
type looks struct {
	look func(context.Context, uint64) (identity.Publication, error)
}

func (l *looks) Acknowledged(ctx context.Context, generation uint64) (identity.Publication, error) {
	return l.look(ctx, generation)
}

func (*looks) Refresh(context.Context) error { return errors.New("SYNTHETIC_RENEWAL") }

func (*looks) Lease(context.Context, identity.Publication) (capability.CurrentOwnerApproval, error) {
	return nil, errors.New("SYNTHETIC_LEASE")
}

func edits(t *testing.T) (*Capability, *pended) {
	t.Helper()
	port := &pended{snapshot: delivery.Snapshot{Revision: 1, Folders: map[string]string{folderA: ""},
		Current: delivery.Identity{ProfileID: profile, OwnerID: "owner", ComputerID: computer, Generation: 7}}}
	made := 0
	owner, err := New(DeliveryDeps{
		Identity: delivery.Identity{ProfileID: profile, OwnerID: "owner", ComputerID: computer},
		Gate:     &sync.Mutex{}, Store: port, Outcomes: port, Clock: noon{},
		NewID: func() (string, error) { made++; return "receipt-" + strconv.Itoa(made), nil },
		Publication: &looks{func(_ context.Context, generation uint64) (identity.Publication, error) {
			return identity.Publication{Fence: "2", StoreRevision: "3", SettingsRevision: "4",
				Generation: strconv.FormatUint(generation, 10), ApprovalDigest: "digest", PublishOperationID: "publish"}, nil
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return owner, port
}

// held counts the releases of the writer's hold over the real records.
type held struct {
	capability.FolderRecords
	released int
}

func (h *held) Release(ctx context.Context, operationID string) {
	if ctx.Err() == nil {
		h.released++
	}
	h.FolderRecords.Release(ctx, operationID)
}

// picked answers the preview's read of the chosen file.
type picked struct{ capability.FolderBrowser }

func (picked) Snapshot(_ context.Context, s capability.FolderScope) (*capability.FolderContent, error) {
	return &capability.FolderContent{Root: workspace.Root{Path: "/farol-folders/a", Device: "1", Inode: "2"},
		WorkspaceID: s.WorkspaceID, RelativePath: s.RelativePath, Bytes: 4, SHA256: strings.Repeat("a", 64)}, nil
}

// commands is the folder owner over the real writer of a recorded document and
// the real delivery owner of its generation.
func commands(t *testing.T, documentText string) (*foldersvc.Service, *held, *Capability, *pended) {
	t.Helper()
	kept, _ := records(t, documentText)
	hold := &held{FolderRecords: kept}
	adapter, port := edits(t)
	read, err := settings.Read(kept.Current(context.Background()))
	if err != nil {
		t.Fatal(err)
	}
	port.snapshot.Current.Generation = read.Computer.Generation
	made := 0
	owner := foldersvc.New(foldersvc.Deps{Facts: func() folder.Facts { return folder.Facts{} },
		Enter: func(string) (func(), bool) { return func() {}, true }, WithTimeout: context.WithTimeout, Records: hold,
		Folders: foldercap.New(foldercap.Deps{}), Browser: picked{}, Edits: adapter, Now: noon{}.Now,
		NewID: func() string { made++; return "00000000-0000-4000-8000-0000000000e" + strconv.Itoa(made) }})
	return owner, hold, adapter, port
}

func previewed(t *testing.T, owner *foldersvc.Service) string {
	t.Helper()
	ctx := context.Background()
	admitted, err := owner.Prepare(ctx, foldersvc.PrepareCommand{WorkspaceID: folderA})
	if err != nil || admitted.Status != connector.RecordDone {
		t.Fatal(admitted, err)
	}
	shown, err := owner.Preview(ctx, foldersvc.PreviewCommand{WorkspaceID: folderA, Answer: folder.PickChosen, Path: admitted.Root + "/a.txt"})
	if err != nil || shown.Status != connector.RecordDone {
		t.Fatal(shown, err)
	}
	return shown.Preview.OperationID
}

func applied(t *testing.T, ctx context.Context, owner *foldersvc.Service, id string) connector.Outcome {
	t.Helper()
	result, err := owner.Apply(ctx, foldersvc.ApplyCommand{OperationID: id, OldText: "a", NewText: "b"})
	if err != nil {
		t.Fatal(err)
	}
	return result.Outcome
}

func answered(t *testing.T, label string, got connector.Outcome, status connector.RecordStatus, code string) {
	t.Helper()
	if got.Status != status || got.Code != code {
		t.Error(label, "answered", got.Status, got.Code)
	}
}

// sought is a publication that waits for the request to end.
func sought(e *Capability, end func()) {
	e.dependencies.Publication.(*looks).look = func(ctx context.Context, _ uint64) (identity.Publication, error) {
		end()
		select {
		case <-ctx.Done():
			return identity.Publication{}, ctx.Err()
		case <-time.After(2 * time.Second):
			return identity.Publication{}, errors.New("SYNTHETIC_STALLED")
		}
	}
}

func TestEditsAreComposedOnlyOfEveryPart(t *testing.T) {
	ctx := context.Background()
	composed, store := edits(t)
	if composed.Ready(ctx) != nil || composed.dependencies.Store != repo.DeliveryStore(store) {
		t.Fatal(composed)
	}
	for name, drop := range map[string]func(*DeliveryDeps){
		"no record":      func(d *DeliveryDeps) { d.Store = nil },
		"no publication": func(d *DeliveryDeps) { d.Publication = nil },
	} {
		d := composed.dependencies
		drop(&d)
		if made, err := New(d); made != nil || !errors.Is(err, errInvalid) {
			t.Error(name, made, err)
		}
	}
	// A launch without a mutation owner serves the commands with no edit.
	var none *Capability
	for name, edits := range map[string]capability.FolderEdits{"an absent one": none, "none at all": &Capability{}} {
		if edits.Ready(ctx) == nil {
			t.Error(name, "takes an edit")
		}
	}
}
