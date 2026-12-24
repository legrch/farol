package folder

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/delivery"
	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/folder"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

const (
	profile  = "00000000-0000-4000-8000-0000000000dd"
	computer = "00000000-0000-4000-8000-0000000000cc"
	edited   = "00000000-0000-4000-8000-0000000000ee"
)

type clock struct{}

func (clock) Now() time.Time { return time.UnixMilli(1791100800000) }

// pended is the delivery owner's store and outcomes in memory.
type pended struct {
	snapshot delivery.Snapshot
	out      *delivery.Outcome
	sent     []delivery.EditInput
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
func (p *pended) CompareAndSet(ctx context.Context, c delivery.Change) (delivery.SaveResult, error) {
	defer during(ctx, p.saving)
	p.snapshot.Revision++
	p.snapshot.Pending = c.Next
	p.snapshot.VerificationInvalidated = p.snapshot.VerificationInvalidated || c.InvalidateVerification
	if c.InvalidateVerification {
		p.snapshot.Checked = ""
	}
	readback := p.snapshot
	return delivery.SaveResult{Publication: delivery.Committed, Readback: &readback}, nil
}
func (p *pended) Execute(ctx context.Context, s delivery.Selection, r delivery.EditInput) (*delivery.Outcome, error) {
	p.sent = append(p.sent, r)
	defer during(ctx, p.executing)
	before := r.Operation.ExpectedSHA256
	p.out = &delivery.Outcome{OperationID: s.OperationID, WorkspaceID: r.WorkspaceID, ComputerGeneration: s.ComputerGeneration,
		Phase: "completed", Publication: "durable", Receipt: &delivery.EffectReceipt{Operation: "edit",
			RelativePath: r.Operation.RelativePath, Bytes: 12, Replacements: 1, BeforeSHA256: &before, AfterSHA256: strings.Repeat("b", 64)}}
	return p.out, nil
}
func (p *pended) Observe(context.Context, delivery.Selection, delivery.Observation) (*delivery.Outcome, error) {
	return p.out, nil
}

func edits(t *testing.T) (Edits, *pended) {
	t.Helper()
	port := &pended{snapshot: delivery.Snapshot{Revision: 1, Folders: map[string]string{folderA: ""},
		Current: delivery.Identity{ProfileID: profile, OwnerID: "owner", ComputerID: computer, Generation: 7}}}
	made := 0
	owner, err := delivery.NewDelivery(delivery.DeliveryDependencies{
		Identity: delivery.Identity{ProfileID: profile, OwnerID: "owner", ComputerID: computer},
		Gate:     &sync.Mutex{}, ServiceGate: &sync.Mutex{}, Store: port, Outcomes: port, Clock: clock{},
		NewID: func() (string, error) { made++; return "receipt-" + strconv.Itoa(made), nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	return Edits{Delivery: owner, Publication: func(_ context.Context, generation uint64) (connector.Publication, error) {
		return connector.Publication{Fence: "2", StoreRevision: "3", SettingsRevision: "4",
			Generation: strconv.FormatUint(generation, 10), ApprovalDigest: "digest", PublishOperationID: "publish"}, nil
	}}, port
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
		offered.Receipt.ID == "" || len(port.sent) != 1 || port.sent[0].Operation.Edits[0] != (delivery.TextEdit{OldText: "old", NewText: "new"}) {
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
	var e Edits
	_, applied := e.Apply(ctx, capability.FolderEdit{})
	_, observed := e.Observe(ctx, capability.FolderPending{})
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
func commands(t *testing.T, document string) (*service.Service, *held, *Edits, *pended) {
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
	owner := service.New(service.Dependencies{WithTimeout: context.WithTimeout, Records: hold, Browser: picked{}, Edits: &adapter, Now: clock{}.Now,
		NewID: func() string { made++; return "00000000-0000-4000-8000-0000000000e" + strconv.Itoa(made) }})
	return owner, hold, &adapter, port
}

func previewed(t *testing.T, owner *service.Service) string {
	t.Helper()
	ctx := context.Background()
	admitted, err := owner.Prepare(ctx, service.PrepareCommand{WorkspaceID: folderA})
	if err != nil || admitted.Status != service.Done {
		t.Fatal(admitted, err)
	}
	shown, err := owner.Preview(ctx, service.PreviewCommand{WorkspaceID: folderA, Answer: service.PickChosen, Path: admitted.Root + "/a.txt"})
	if err != nil || shown.Status != service.Done {
		t.Fatal(shown, err)
	}
	return shown.Preview.OperationID
}

func applied(t *testing.T, ctx context.Context, owner *service.Service, id string) service.Outcome {
	t.Helper()
	result, err := owner.Apply(ctx, service.ApplyCommand{OperationID: id, OldText: "a", NewText: "b"})
	if err != nil {
		t.Fatal(err)
	}
	return result.Outcome
}

func answered(t *testing.T, label string, got service.Outcome, status service.Status, code string) {
	t.Helper()
	if got.Status != status || got.Code != code {
		t.Error(label, "answered", got.Status, got.Code)
	}
}

// sought is a publication that waits for the request to end.
func sought(e *Edits, end func()) {
	e.Publication = func(ctx context.Context, _ uint64) (connector.Publication, error) {
		end()
		select {
		case <-ctx.Done():
			return connector.Publication{}, ctx.Err()
		case <-time.After(2 * time.Second):
			return connector.Publication{}, errors.New("SYNTHETIC_STALLED")
		}
	}
}

func TestAnEditOfAnEndedRequestIsNotSent(t *testing.T) {
	for name, one := range map[string]struct {
		arrange func(cancel context.CancelFunc, e *Edits, p *pended)
		status  service.Status
		code    string
		sent    int
	}{
		"before admission": {func(cancel context.CancelFunc, _ *Edits, _ *pended) { cancel() },
			service.Refused, rules.CodeMutationFailed, 0},
		"while the publication is sought": {func(cancel context.CancelFunc, e *Edits, _ *pended) { sought(e, cancel) },
			service.Refused, rules.CodeMutationFailed, 0},
		"a deadline on a stalled publication": {func(_ context.CancelFunc, e *Edits, _ *pended) { sought(e, func() {}) },
			service.Refused, rules.CodeMutationFailed, 0},
		"before the pending publication": {func(cancel context.CancelFunc, _ *Edits, p *pended) {
			p.loading = func(context.Context) { cancel() }
		}, service.Refused, rules.CodeMutationFailed, 0},
		"during the pending publication": {func(cancel context.CancelFunc, _ *Edits, p *pended) {
			p.saving = func(context.Context) { cancel() }
		}, service.Unknown, rules.CodeMutationUnknown, 0},
		"after dispatch": {func(cancel context.CancelFunc, _ *Edits, p *pended) {
			p.executing = func(context.Context) { cancel() }
		}, service.Unknown, rules.CodeMutationUnknown, 1},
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
		answered(t, name+" again", applied(t, context.Background(), owner, id), service.Refused, rules.CodePreviewNotFound)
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
	answered(t, "ended", applied(t, ended, owner, id), service.Refused, rules.CodeMutationFailed)
	id = previewed(t, owner)
	answered(t, "next", applied(t, context.Background(), owner, id), service.Done, "")
	if len(port.sent) != 1 {
		t.Fatal(len(port.sent))
	}
}

func TestAnEditOverAnUnreadRecordIsRefused(t *testing.T) {
	ctx := context.Background()
	owner, _, adapter, port := commands(t, "write")
	port.unread = errors.New("SYNTHETIC_UNREAD")
	revision := port.snapshot.Revision
	answered(t, "unread", applied(t, ctx, owner, previewed(t, owner)), service.Refused, rules.CodeMutationFailed)
	if _, err := adapter.Observe(ctx, capability.FolderPending{}); !errors.Is(err, port.unread) || errors.Is(err, capability.EditUnsent) {
		t.Fatal("an observation proves nothing", err)
	}
	if len(port.sent) != 0 || port.snapshot.Revision != revision || port.snapshot.Pending != nil {
		t.Fatal("something was saved or sent", port.sent, port.snapshot.Pending)
	}
	port.unread = nil
	answered(t, "next", applied(t, ctx, owner, previewed(t, owner)), service.Done, "")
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
		Phase: "failed", Publication: "durable", Failure: &delivery.Failure{Code: "WORKSPACE_MUTATION_CONFLICT", Source: "operation-store"}}
	observe := func(c context.Context) service.Outcome {
		result, err := owner.Observe(c, service.ObserveQuery{OperationID: saved})
		if err != nil {
			t.Fatal(err)
		}
		return result.Outcome
	}
	acknowledge := func(c context.Context) service.Outcome {
		result, err := owner.Acknowledge(c, service.AcknowledgeCommand{OperationID: saved})
		if err != nil {
			t.Fatal(err)
		}
		return result.Outcome
	}
	answered(t, "observe ended", observe(ended), service.Refused, rules.CodeResultPending)
	answered(t, "observe", observe(ctx), service.Done, "WORKSPACE_MUTATION_CONFLICT")
	answered(t, "acknowledge ended", acknowledge(ended), service.Refused, rules.CodeResultPending)
	if port.snapshot.Pending == nil {
		t.Fatal("an ended request cleared the record")
	}
	answered(t, "acknowledge", acknowledge(ctx), service.Done, "")
}
