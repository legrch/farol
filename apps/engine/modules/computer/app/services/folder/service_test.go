package folder

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

const (
	folderA = "00000000-0000-4000-8000-000000000001"
	folderB = "00000000-0000-4000-8000-00000000000b"
	folderC = "00000000-0000-4000-8000-00000000000c"
	pendedA = "00000000-0000-4000-8000-0000000000ee"
)

// world is every port of the service over one document held in memory, which
// the real domain rules change.
type world struct {
	t      *testing.T
	doc    *document.Object
	disk   map[string]authority.RootIdentity
	linked map[string]bool
	// journal and unreadable are what the historical journal answers.
	journal    *capability.FolderRecorded
	unreadable error
	// failing and unreached are measurements that answer with an error.
	failing, unreached map[string]error
	running            bool
	now                time.Time
	ids                int
	calls              []string
	// hung are roots whose measurement returns only when its channel closes, and
	// looked counts the measurements that reached them.
	hung   map[string]chan struct{}
	looked atomic.Int32
	// entered is told of a measurement that hangs, where it is set.
	entered chan struct{}
	// told is the context of the last read of a folder.
	told context.Context
	// during runs while a folder is read.
	during func()
	// landed are the writes that reach the document though their answer is
	// replaced.
	landed map[string]bool
	// reading runs while the historical journal is read.
	reading func()
	// hides is the write after which the document cannot be shown.
	hides string
	// answers replace what the owners would say.
	recorded map[string]connector.Recorded
	failed   error
	// taken: another holds the authority. holding counts the holds of it, and
	// writing runs while the settings are written.
	taken     bool
	holding   int
	writing   func()
	found     capability.FolderRoot
	offered   *capability.FolderOffer
	notReady  error
	ackFailed error
}

// opened is one saved document of the recorded rows: ready, write, twin,
// pending or legacy.
func opened(t *testing.T, name string) (*world, *Service) {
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
	w := &world{t: t, linked: map[string]bool{}, failing: map[string]error{}, unreached: map[string]error{}, recorded: map[string]connector.Recorded{},
		now: time.Date(2026, 10, 4, 9, 0, 0, 0, time.UTC),
		disk: map[string]authority.RootIdentity{
			"/farol-folders/a": {Device: "1", Inode: "2"}, "/farol-folders/b": {Device: "1", Inode: "20"},
			"/farol-folders/c": {Device: "1", Inode: "30"},
		}}
	for _, one := range table.Cases {
		if one.Name == "document:"+name {
			value, err := document.Decode([]byte(one.Document))
			if err != nil {
				t.Fatal(err)
			}
			w.doc, _ = value.(*document.Object)
		}
	}
	if w.doc == nil {
		t.Fatal("no document", name)
	}
	return w, New(Dependencies{WithTimeout: context.WithTimeout, Records: w, Roots: w, Browser: w, Edits: w, Journal: w, Connector: w, Authority: w,
		BuildID: strings.Repeat("a", 64), Home: "/farol-folders/home",
		Now: func() time.Time { return w.now },
		NewID: func() string {
			w.ids++
			return "00000000-0000-4000-9000-" + strconv.Itoa(100000000000+w.ids)
		}})
}

func (w *world) HoldChange(context.Context) (func(), bool) {
	if w.taken {
		return nil, false
	}
	w.holding++
	return func() { w.holding-- }, true
}

func (w *world) note(call string) { w.calls = append(w.calls, call) }

// called counts one kind of call.
func (w *world) called(kind string) int {
	count := 0
	for _, call := range w.calls {
		if call == kind {
			count++
		}
	}
	return count
}

func (w *world) Current(context.Context) *document.Object {
	if w.hides != "" && w.called(w.hides) != 0 {
		return nil
	}
	return w.doc
}

func (w *world) write(kind string, change settings.Change) connector.Recorded {
	w.note(kind)
	if w.writing != nil {
		w.writing()
	}
	if answer, scripted := w.recorded[kind]; scripted {
		if w.landed[kind] {
			w.doc, _ = change(w.doc)
		}
		return answer
	}
	next, err := change(w.doc)
	if err != nil {
		return connector.Recorded{Status: Refused, Code: err.Error(), Document: w.doc}
	}
	w.doc = next
	return connector.Recorded{Status: Done, Document: next}
}

func (w *world) Add(_ context.Context, c settings.AddCommand) connector.Recorded {
	return w.write("add", settings.Ruled(func(s settings.State) (settings.Delta, error) { return settings.Add(s, c) }))
}
func (w *world) Check(_ context.Context, c settings.CheckCommand) connector.Recorded {
	return w.write("check", settings.Ruled(func(s settings.State) (settings.Delta, error) { return settings.Check(s, c) }))
}
func (w *world) Bind(_ context.Context, c settings.BindCommand) connector.Recorded {
	return w.write("bind", settings.Ruled(func(s settings.State) (settings.Delta, error) { return settings.Bind(s, c) }))
}
func (w *world) Verify(_ context.Context, c capability.FolderVerification) connector.Recorded {
	if c.Revision != nil && *c.Revision != w.doc.Count("revision") {
		w.note("verify")
		return connector.Recorded{Status: Refused, Code: "AUTHORITY_CHANGE_IN_PROGRESS", Document: w.doc}
	}
	return w.write("verify", settings.Ruled(func(s settings.State) (settings.Delta, error) { return settings.Verify(s, c.Command) }))
}
func (w *world) Withdraw(_ context.Context, o []settings.Observation, closed bool) connector.Recorded {
	if closed {
		w.note("withdraw")
		return connector.Recorded{Status: Refused, Code: "AUTHORITY_CHANGE_IN_PROGRESS", Document: w.doc}
	}
	return w.write("withdraw", settings.Withdrawal(o))
}
func (w *world) MarkUnknown(_ context.Context, workspaceID string) connector.Recorded {
	return w.write("uncertain", settings.Ruled(func(s settings.State) (settings.Delta, error) { return settings.MarkUnknown(s, workspaceID) }))
}
func (w *world) Read(context.Context, capability.FolderPending) (*capability.FolderRecorded, error) {
	w.note("journal")
	if w.reading != nil {
		w.reading()
	}
	return w.journal, w.unreadable
}
func (w *world) ClearEdit(context.Context, string) connector.Recorded {
	return w.write("clear", settings.ClearEdit)
}
func (w *world) ReleaseEdit(context.Context, string) { w.note("release") }

func (w *world) Identity(root string) (authority.RootIdentity, error) {
	if mounted := w.hung[root]; mounted != nil {
		w.looked.Add(1)
		if w.entered != nil {
			w.entered <- struct{}{}
		}
		<-mounted
	}
	if err := w.failing[root]; err != nil {
		return authority.RootIdentity{}, err
	}
	identity, found := w.disk[root]
	if !found {
		return identity, repo.RootGone
	}
	return identity, nil
}
func (w *world) Reachable(root string) error {
	if w.linked[root] {
		return repo.RootGone
	}
	return w.unreached[root]
}
func (w *world) Running() bool { return w.running }

// root is what a read finds: the disk's own answer unless the test says other.
func (w *world) root(workspaceID string) capability.FolderRoot {
	if w.found != (capability.FolderRoot{}) {
		return w.found
	}
	state, err := settings.Read(w.doc)
	if err != nil {
		w.t.Fatal(err)
	}
	saved := find(state, workspaceID)
	identity := w.disk[saved.Root]
	return capability.FolderRoot{Path: saved.Root, Device: identity.Device, Inode: identity.Inode}
}

func (w *world) read(ctx context.Context, kind string) error {
	w.note(kind)
	w.told = ctx
	if w.during != nil {
		w.during()
		w.during = nil
	}
	return w.failed
}

func (w *world) Inspect(ctx context.Context, s capability.FolderScope) (*capability.FolderInspection, error) {
	root := w.root(s.WorkspaceID)
	if err := w.read(ctx, "inspect"); err != nil {
		return nil, err
	}
	return &capability.FolderInspection{Root: root}, nil
}
func (w *world) List(ctx context.Context, s capability.FolderScope) (*capability.FolderListing, error) {
	root := w.root(s.WorkspaceID)
	if err := w.read(ctx, "list"); err != nil {
		return nil, err
	}
	return &capability.FolderListing{Root: root, Entries: []string{"a.txt"}}, nil
}
func (w *world) Search(ctx context.Context, s capability.FolderScope) (*capability.FolderMatches, error) {
	root := w.root(s.WorkspaceID)
	if err := w.read(ctx, "search"); err != nil {
		return nil, err
	}
	return &capability.FolderMatches{Root: root, Matches: []rules.Match{{Path: "a.txt", Line: 3}}}, nil
}
func (w *world) Snapshot(ctx context.Context, s capability.FolderScope) (*capability.FolderContent, error) {
	root := w.root(s.WorkspaceID)
	if err := w.read(ctx, "snapshot"); err != nil {
		return nil, err
	}
	return &capability.FolderContent{Root: root, WorkspaceID: s.WorkspaceID, RelativePath: s.RelativePath, Bytes: 4,
		SHA256: strings.Repeat("f", 64)}, nil
}

func (w *world) Ready(context.Context) error { return w.notReady }

func (w *world) offer(kind string) (*capability.FolderOffer, error) {
	w.note(kind)
	if w.offered == nil {
		return nil, errors.New("SYNTHETIC_LOST_ANSWER")
	}
	out := *w.offered
	return &out, nil
}
func (w *world) Apply(context.Context, capability.FolderEdit) (*capability.FolderOffer, error) {
	return w.offer("edit")
}
func (w *world) Observe(context.Context, capability.FolderPending) (*capability.FolderOffer, error) {
	return w.offer("observe")
}
func (w *world) Acknowledge(context.Context, capability.FolderReceipt) error {
	w.note("ack")
	return w.ackFailed
}

// completed is an edit that wrote.
var completed = &capability.FolderOffer{Receipt: capability.FolderReceipt{ID: "1"}, OperationID: pendedA, WorkspaceID: folderA,
	Phase: "completed", Written: &capability.FolderWritten{RelativePath: "a.txt"}, Retention: "durable"}

func must[T any](t *testing.T) func(T, error) T {
	return func(value T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
}

func expect(t *testing.T, got Outcome, status Status, code string) {
	t.Helper()
	if got.Status != status || got.Code != code {
		t.Fatalf("answered %d %q, want %d %q", got.Status, got.Code, status, code)
	}
}

func TestOnlyARefusalNamesItsOwnCode(t *testing.T) {
	refusal, lost := &rules.Failure{Code: "WORKSPACE_NOT_TEXT"}, &rules.Failure{Code: "WORKSPACE_NOT_TEXT", Unknown: true}
	if disclosed(refusal) != "WORKSPACE_NOT_TEXT" || disclosed(lost) != rules.CodeReadFailed || disclosed(errors.New("x")) != rules.CodeReadFailed {
		t.Fatal("disclosed")
	}
	// A list and an inspection keep only the known causes, refused or not.
	if cause(refusal) != rules.CodeReadFailed || cause(&rules.Failure{Code: "AUTHORITY_EXPIRED", Unknown: true}) != "AUTHORITY_EXPIRED" {
		t.Fatal("cause")
	}
}

func TestATimeIsSpelledAsTheFileSpellsIt(t *testing.T) {
	at := time.Date(2026, 10, 4, 12, 0, 0, 5_000_000, time.FixedZone("x", 3*3600))
	if moment(at) != "2026-10-04T09:00:00.005Z" {
		t.Fatal(moment(at))
	}
}

// limited fails a record write whose context the caller can end or which has no
// time limit.
type limited struct {
	*world
	writes map[string]bool
	// leave is the caller of a withdrawal, who goes as its write begins: he still
	// ends the looks before it.
	leave context.CancelFunc
}

func (l limited) seen(ctx context.Context, kind string) {
	l.t.Helper()
	l.writes[kind] = true
	if _, bounded := ctx.Deadline(); !bounded || ctx.Err() != nil {
		l.t.Error(kind, "was written under", ctx.Err(), bounded)
	}
}

func (l limited) Add(ctx context.Context, c settings.AddCommand) connector.Recorded {
	l.seen(ctx, "add")
	return l.world.Add(ctx, c)
}
func (l limited) Check(ctx context.Context, c settings.CheckCommand) connector.Recorded {
	l.seen(ctx, "check")
	return l.world.Check(ctx, c)
}
func (l limited) Bind(ctx context.Context, c settings.BindCommand) connector.Recorded {
	l.seen(ctx, "bind")
	return l.world.Bind(ctx, c)
}
func (l limited) Verify(ctx context.Context, c capability.FolderVerification) connector.Recorded {
	l.seen(ctx, "verify")
	return l.world.Verify(ctx, c)
}
func (l limited) Withdraw(ctx context.Context, o []settings.Observation, closed bool) connector.Recorded {
	l.leave()
	l.seen(ctx, "withdraw")
	return l.world.Withdraw(ctx, o, closed)
}
func (l limited) MarkUnknown(ctx context.Context, workspaceID string) connector.Recorded {
	l.seen(ctx, "uncertain")
	return l.world.MarkUnknown(ctx, workspaceID)
}
func (l limited) ClearEdit(ctx context.Context, operationID string) connector.Recorded {
	l.seen(ctx, "clear")
	return l.world.ClearEdit(ctx, operationID)
}
func (l limited) ReleaseEdit(ctx context.Context, operationID string) {
	l.seen(ctx, "release")
	l.world.ReleaseEdit(ctx, operationID)
}

func TestEveryRecordWriteIsDetachedAndBounded(t *testing.T) {
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	present, leave := context.WithCancel(context.Background())
	defer leave()
	writes := map[string]bool{}
	over := func(document string) (*world, *Service) {
		w, s := opened(t, document)
		s.deps.Records = limited{w, writes, leave}
		return w, s
	}
	_, s := over("ready")
	_, _ = s.Verify(ended, VerifyCommand{WorkspaceID: folderA})
	_, _ = s.Check(ended, CheckCommand{WorkspaceID: folderA})
	_, _ = s.Verify(ended, VerifyCommand{WorkspaceID: "00000000-0000-4000-8000-00000000000b"})
	w, s := over("ready")
	delete(w.disk, "/farol-folders/a")
	_, _ = s.Withdraw(present, WithdrawCommand{Facts: func() Facts { return Facts{} }})
	w, s = over("legacy")
	w.journal = &capability.FolderRecorded{Phase: "prepared"}
	_, _ = s.Observe(context.Background(), ObserveQuery{OperationID: pendedA})
	_, _ = s.Acknowledge(context.Background(), AcknowledgeCommand{OperationID: pendedA})
	w, s = over("write")
	w.offered = completed
	_, _ = s.Apply(ended, ApplyCommand{OperationID: previewed(t, s), OldText: "a", NewText: "b"})
	w, s = over("ready")
	picked := must[*PickResult](t)(s.Pick(context.Background(), PickCommand{Picked: Picked{Answer: PickChosen, Root: "/farol-folders/c",
		Label: "c", Identity: w.disk["/farol-folders/c"]}}))
	_, _ = s.Add(ended, AddCommand{SelectionID: picked.SelectionID})
	for _, kind := range []string{"add", "check", "bind", "verify", "withdraw", "uncertain", "clear", "release"} {
		if !writes[kind] {
			t.Error(kind, "was not reached")
		}
	}
}
