package delivery_test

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

	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/delivery"
	foldercap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/folder"
	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	deliverydomain "github.com/legrch/farol/apps/engine/modules/computer/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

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

func (m *memory) Save(next *document.Object, fence repo.DocumentFence) (bool, error) {
	for _, check := range []func() error{fence.BeforeWrite, fence.BeforePublication} {
		if check != nil {
			if err := check(); err != nil {
				return false, err
			}
		}
	}
	m.saved, m.writes = next, m.writes+1
	return true, nil
}

func (m *memory) SaveConditional(_, _ *document.Object, _ repo.DocumentFence) repo.DocumentWrite {
	return repo.DocumentWrite{Publication: settings.DocumentNotWritten}
}

func (m *memory) Fence()      {}
func (m *memory) Room() error { return nil }

// records is the folders' record over the owner of one document of the recorded rows.
func records(t *testing.T, name string) (app.Folders, *memory) {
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
	owner := app.New(app.Dependencies{Documents: file, NewID: func() string { return folderA }})
	out := app.Folders{Settings: owner}
	if out.Current(context.Background()) != nil {
		t.Fatal("nothing is shown before the owner read the file")
	}
	if _, err := owner.Initialize(context.Background(), app.InitializeCommand{}); err != nil {
		t.Fatal(err)
	}
	return out, file
}

type clock struct{}

func (clock) Now() time.Time { return time.UnixMilli(1791100800000) }

// pended is the delivery owner's store and outcomes in memory.
type pended struct {
	snapshot deliverydomain.Snapshot
	out      *delivery.Outcome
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

func (p *pended) Load(ctx context.Context) (deliverydomain.Snapshot, error) {
	during(ctx, p.loading)
	if p.unread != nil {
		return deliverydomain.Snapshot{}, p.unread
	}
	return p.snapshot, ctx.Err()
}
func (p *pended) CompareAndSet(ctx context.Context, c deliverydomain.Change) (delivery.SaveResult, error) {
	defer during(ctx, p.saving)
	p.snapshot.Revision++
	p.snapshot.Pending = c.Next
	p.snapshot.VerificationInvalidated = p.snapshot.VerificationInvalidated || c.InvalidateVerification
	if c.InvalidateVerification {
		p.snapshot.Checked = ""
	}
	readback := p.snapshot
	return delivery.SaveResult{Publication: deliverydomain.Committed, Readback: &readback}, nil
}
func (p *pended) Execute(ctx context.Context, s capability.EditSelection, r capability.EditInput) (*delivery.Outcome, error) {
	p.sent = append(p.sent, r)
	defer during(ctx, p.executing)
	before := r.Operation.ExpectedSHA256
	p.out = &delivery.Outcome{OperationID: s.OperationID, WorkspaceID: r.WorkspaceID, ComputerGeneration: s.ComputerGeneration,
		Phase: "completed", Publication: "durable", Receipt: &state.EffectReceipt{Operation: "edit",
			RelativePath: r.Operation.RelativePath, Bytes: 12, Replacements: 1, BeforeSHA256: &before, AfterSHA256: strings.Repeat("b", 64)}}
	return p.out, nil
}
func (p *pended) Observe(context.Context, capability.EditSelection, capability.EditObservation) (*delivery.Outcome, error) {
	return p.out, nil
}

// looks is what the delivery asks of the publication: a look, answered by the
// function of the moment.
type looks struct {
	look func(context.Context, uint64) (wire.Publication, error)
}

func (l *looks) Acknowledged(ctx context.Context, generation uint64) (wire.Publication, error) {
	return l.look(ctx, generation)
}
func (*looks) Refresh(context.Context) error { return errors.New("SYNTHETIC_RENEWAL") }
func (*looks) Lease(context.Context, wire.Publication) (capability.CurrentOwnerApproval, error) {
	return nil, errors.New("SYNTHETIC_LEASE")
}

func edits(t *testing.T) (delivery.Folders, *pended) {
	t.Helper()
	port := &pended{snapshot: deliverydomain.Snapshot{Revision: 1, Folders: map[string]string{folderA: ""},
		Current: delivery.Identity{ProfileID: profile, OwnerID: "owner", ComputerID: computer, Generation: 7}}}
	made := 0
	owner, err := delivery.New(delivery.DeliveryDependencies{
		Identity: delivery.Identity{ProfileID: profile, OwnerID: "owner", ComputerID: computer},
		Gate:     &sync.Mutex{}, ServiceGate: &sync.Mutex{}, Store: port, Outcomes: port, Clock: clock{},
		NewID: func() (string, error) { made++; return "receipt-" + strconv.Itoa(made), nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	return delivery.Folders{Delivery: owner, Publication: &looks{func(_ context.Context, generation uint64) (wire.Publication, error) {
		return wire.Publication{Fence: "2", StoreRevision: "3", SettingsRevision: "4",
			Generation: strconv.FormatUint(generation, 10), ApprovalDigest: "digest", PublishOperationID: "publish"}, nil
	}}}, port
}

func TestAnEditIsSentOnceOfferedAndAcknowledged(t *testing.T) {
	ctx := context.Background()
	e, port := edits(t)
	edit := capability.FolderEdit{OperationID: edited, Generation: 7, WorkspaceID: folderA, RelativePath: "a.txt",
		BeforeSHA256: strings.Repeat("a", 64), OldText: "old", NewText: "new"}
	offered, err := e.Apply(ctx, edit)
	if err != nil {
		t.Fatal(err)
	}
	if offered.Phase != "completed" || offered.Retention != "durable" || offered.Written == nil || offered.Written.Bytes != 12 ||
		offered.Receipt.ID == "" || len(port.sent) != 1 || port.sent[0].Operation.Edits[0] != (state.TextEdit{OldText: "old", NewText: "new"}) {
		t.Fatalf("%+v", offered)
	}
	observed, err := e.Observe(ctx, offered.Receipt.Pending)
	if err != nil || observed.Receipt != offered.Receipt || len(port.sent) != 1 {
		t.Fatal(observed, err)
	}
	if err := e.Acknowledge(ctx, offered.Receipt); err != nil || port.snapshot.Pending != nil {
		t.Fatal(err)
	}
	if _, err := e.Apply(ctx, edit); err == nil || len(port.sent) != 1 {
		t.Fatal("the edit was sent again")
	}
}

func TestAnUncomposedOwnerTakesNoEdit(t *testing.T) {
	ctx := context.Background()
	var e delivery.Folders
	_, applied := e.Apply(ctx, capability.FolderEdit{})
	_, observed := e.Observe(ctx, rules.Pending{})
	if e.Ready(ctx) == nil || applied == nil || observed == nil || e.Acknowledge(ctx, capability.FolderReceipt{}) == nil {
		t.Fatal("an absent owner was used")
	}
}

// held counts the releases of the writer's hold over the real records.
type held struct {
	capability.FolderRecords
	released int
}

func (h *held) ReleaseEdit(ctx context.Context, operationID string) {
	if ctx.Err() == nil {
		h.released++
	}
	h.FolderRecords.ReleaseEdit(ctx, operationID)
}

// picked answers the preview's read of the chosen file.
type picked struct{ capability.FolderBrowser }

func (picked) Snapshot(_ context.Context, s capability.FolderScope) (*capability.FolderContent, error) {
	return &capability.FolderContent{Root: capability.FolderRoot{Path: "/farol-folders/a", Device: "1", Inode: "2"},
		WorkspaceID: s.WorkspaceID, RelativePath: s.RelativePath, Bytes: 4, SHA256: strings.Repeat("a", 64)}, nil
}

// commands is the folder owner over the real writer of a recorded document and
// the real delivery owner of its generation.
func commands(t *testing.T, document string) (*service.Service, *held, *delivery.Folders, *pended) {
	t.Helper()
	kept, _ := records(t, document)
	hold := &held{FolderRecords: kept}
	adapter, port := edits(t)
	state, err := settings.Read(kept.Current(context.Background()))
	if err != nil {
		t.Fatal(err)
	}
	port.snapshot.Current.Generation = state.Computer.Generation
	made := 0
	owner := service.New(service.Dependencies{WithTimeout: context.WithTimeout, Records: hold,
		Folders: foldercap.New(foldercap.Dependencies{}), Browser: picked{}, Edits: &adapter, Now: clock{}.Now,
		NewID: func() string { made++; return "00000000-0000-4000-8000-0000000000e" + strconv.Itoa(made) }})
	return owner, hold, &adapter, port
}

func previewed(t *testing.T, owner *service.Service) string {
	t.Helper()
	ctx := context.Background()
	admitted, err := owner.Prepare(ctx, service.PrepareCommand{WorkspaceID: folderA})
	if err != nil || admitted.Status != connector.RecordDone {
		t.Fatal(admitted, err)
	}
	shown, err := owner.Preview(ctx, service.PreviewCommand{WorkspaceID: folderA, Answer: rules.PickChosen, Path: admitted.Root + "/a.txt"})
	if err != nil || shown.Status != connector.RecordDone {
		t.Fatal(shown, err)
	}
	return shown.Preview.OperationID
}

func applied(t *testing.T, ctx context.Context, owner *service.Service, id string) connector.Outcome {
	t.Helper()
	result, err := owner.Apply(ctx, service.ApplyCommand{OperationID: id, OldText: "a", NewText: "b"})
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
func sought(e *delivery.Folders, end func()) {
	e.Publication.(*looks).look = func(ctx context.Context, _ uint64) (wire.Publication, error) {
		end()
		select {
		case <-ctx.Done():
			return wire.Publication{}, ctx.Err()
		case <-time.After(2 * time.Second):
			return wire.Publication{}, errors.New("SYNTHETIC_STALLED")
		}
	}
}

func TestAnEditOfAnEndedRequestIsNotSent(t *testing.T) {
	for name, one := range map[string]struct {
		arrange func(cancel context.CancelFunc, e *delivery.Folders, p *pended)
		status  connector.RecordStatus
		code    string
		sent    int
	}{
		"before admission": {func(cancel context.CancelFunc, _ *delivery.Folders, _ *pended) { cancel() },
			connector.RecordRefused, rules.CodeMutationFailed, 0},
		"while the publication is sought": {func(cancel context.CancelFunc, e *delivery.Folders, _ *pended) { sought(e, cancel) },
			connector.RecordRefused, rules.CodeMutationFailed, 0},
		"a deadline on a stalled publication": {func(_ context.CancelFunc, e *delivery.Folders, _ *pended) { sought(e, func() {}) },
			connector.RecordRefused, rules.CodeMutationFailed, 0},
		"before the pending publication": {func(cancel context.CancelFunc, _ *delivery.Folders, p *pended) {
			p.loading = func(context.Context) { cancel() }
		}, connector.RecordRefused, rules.CodeMutationFailed, 0},
		"during the pending publication": {func(cancel context.CancelFunc, _ *delivery.Folders, p *pended) {
			p.saving = func(context.Context) { cancel() }
		}, connector.RecordUnknown, rules.CodeMutationUnknown, 0},
		"after dispatch": {func(cancel context.CancelFunc, _ *delivery.Folders, p *pended) {
			p.executing = func(context.Context) { cancel() }
		}, connector.RecordUnknown, rules.CodeMutationUnknown, 1},
	} {
		owner, hold, adapter, port := commands(t, "write")
		id := previewed(t, owner)
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		one.arrange(cancel, adapter, port)
		answered(t, name, applied(t, ctx, owner, id), one.status, one.code)
		cancel()
		if len(port.sent) != one.sent || hold.released != 1 {
			t.Error(name, "sent", len(port.sent), "released", hold.released)
		}
		answered(t, name+" again", applied(t, context.Background(), owner, id), connector.RecordRefused, rules.CodePreviewNotFound)
		if len(port.sent) != one.sent {
			t.Error(name, "was sent again")
		}
	}
}

// A request that has already ended takes nothing of the delivery owner with it.
func TestAnEndedRequestLeavesTheDeliveryOwnerUsable(t *testing.T) {
	owner, _, _, port := commands(t, "write")
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	id := previewed(t, owner)
	answered(t, "ended", applied(t, ended, owner, id), connector.RecordRefused, rules.CodeMutationFailed)
	id = previewed(t, owner)
	answered(t, "next", applied(t, context.Background(), owner, id), connector.RecordDone, "")
	if len(port.sent) != 1 {
		t.Fatal(len(port.sent))
	}
}

func TestAnEditOverAnUnreadRecordIsRefused(t *testing.T) {
	ctx := context.Background()
	owner, _, adapter, port := commands(t, "write")
	port.unread = errors.New("SYNTHETIC_UNREAD")
	revision := port.snapshot.Revision
	answered(t, "unread", applied(t, ctx, owner, previewed(t, owner)), connector.RecordRefused, rules.CodeMutationFailed)
	if _, err := adapter.Observe(ctx, rules.Pending{}); !errors.Is(err, port.unread) || errors.Is(err, capability.EditUnsent) {
		t.Fatal("an observation proves nothing", err)
	}
	if len(port.sent) != 0 || port.snapshot.Revision != revision || port.snapshot.Pending != nil {
		t.Fatal("something was saved or sent", port.sent, port.snapshot.Pending)
	}
	port.unread = nil
	answered(t, "next", applied(t, ctx, owner, previewed(t, owner)), connector.RecordDone, "")
	if len(port.sent) != 1 {
		t.Fatal(len(port.sent))
	}
}

// The owner reads its record once to begin and once more for each edit.
func TestAnEditWhoseLaterReadFailsIsRefused(t *testing.T) {
	ctx := context.Background()
	owner, _, _, port := commands(t, "write")
	reads := 0
	port.loading = func(context.Context) {
		if reads++; reads == 2 {
			port.unread = errors.New("SYNTHETIC_UNREAD")
		}
	}
	revision := port.snapshot.Revision
	answered(t, "unread", applied(t, ctx, owner, previewed(t, owner)), connector.RecordRefused, rules.CodeMutationFailed)
	if reads != 2 || len(port.sent) != 0 || port.snapshot.Revision != revision || port.snapshot.Pending != nil {
		t.Fatal("something was saved or sent", reads, port.sent, port.snapshot.Pending)
	}
	port.unread = nil
	answered(t, "next", applied(t, ctx, owner, previewed(t, owner)), connector.RecordDone, "")
	if len(port.sent) != 1 {
		t.Fatal(len(port.sent))
	}
}

func TestAnEndedRequestNeitherObservesNorAcknowledges(t *testing.T) {
	const saved = "00000000-0000-4000-8000-0000000000ee"
	ctx := context.Background()
	ended, cancel := context.WithCancel(ctx)
	cancel()
	owner, _, _, port := commands(t, "pending")
	port.snapshot.Pending = &delivery.Pending{Backend: "go-owner-v2", OperationID: saved, ProfileID: profile, WorkspaceID: folderA,
		RelativePath: "notes/a.txt", ComputerGeneration: port.snapshot.Current.Generation,
		BeforeSHA256: strings.Repeat("f", 64), SubmittedAt: "2026-10-04T08:59:00.000Z"}
	port.out = &delivery.Outcome{OperationID: saved, WorkspaceID: folderA, ComputerGeneration: port.snapshot.Current.Generation,
		Phase: "failed", Publication: "durable", Failure: &state.OutcomeFailure{Code: "WORKSPACE_MUTATION_CONFLICT", Source: "operation-store"}}
	observe := func(c context.Context) connector.Outcome {
		result, err := owner.Observe(c, service.ObserveQuery{OperationID: saved})
		if err != nil {
			t.Fatal(err)
		}
		return result.Outcome
	}
	acknowledge := func(c context.Context) connector.Outcome {
		result, err := owner.Acknowledge(c, service.AcknowledgeCommand{OperationID: saved})
		if err != nil {
			t.Fatal(err)
		}
		return result.Outcome
	}
	answered(t, "observe ended", observe(ended), connector.RecordRefused, rules.CodeResultPending)
	answered(t, "observe", observe(ctx), connector.RecordDone, "WORKSPACE_MUTATION_CONFLICT")
	answered(t, "acknowledge ended", acknowledge(ended), connector.RecordRefused, rules.CodeResultPending)
	if port.snapshot.Pending == nil {
		t.Fatal("an ended request cleared the record")
	}
	answered(t, "acknowledge", acknowledge(ctx), connector.RecordDone, "")
}

// composing is a mutation owner that records what its delivery stores to.
type composing struct {
	given repo.DeliveryStore
	err   error
}

func (c *composing) Delivery(s repo.DeliveryStore) (*delivery.Capability, error) {
	c.given = s
	return &delivery.Capability{}, c.err
}

func TestEditsAreComposedOnlyOfEveryPart(t *testing.T) {
	store := &pended{}
	published := &looks{}
	owner := &composing{}
	composed, err := delivery.NewFolders(owner, store, published)
	if err != nil || composed.Delivery == nil || composed.Ready(context.Background()) != nil || owner.given != repo.DeliveryStore(store) {
		t.Fatal(composed, err)
	}
	refused := errors.New("SYNTHETIC_OWNER")
	for name, compose := range map[string]func() (delivery.Folders, error){
		"no record":      func() (delivery.Folders, error) { return delivery.NewFolders(owner, nil, published) },
		"no publication": func() (delivery.Folders, error) { return delivery.NewFolders(owner, store, nil) },
		"owner refuses": func() (delivery.Folders, error) {
			return delivery.NewFolders(&composing{err: refused}, store, published)
		},
	} {
		if edits, err := compose(); err == nil || edits.Ready(context.Background()) == nil {
			t.Error(name, edits, err)
		}
	}
	// A launch without a mutation owner serves the commands with no edit.
	var none *composing
	for name, compose := range map[string]func() (delivery.Folders, error){
		"an absent one": func() (delivery.Folders, error) { return delivery.NewFolders(none, store, published) },
		"none at all": func() (delivery.Folders, error) {
			return delivery.NewFolders[interface {
				Delivery(repo.DeliveryStore) (*delivery.Capability, error)
			}](nil, store, published)
		},
	} {
		if edits, err := compose(); err != nil || edits.Delivery != nil || edits.Ready(context.Background()) == nil {
			t.Error(name, edits, err)
		}
	}
}
