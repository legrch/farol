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

	foldercap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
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
	taken   bool
	holding int
	writing func()
	found   capability.FolderRoot
	// timeout is the context function of both owners.
	timeout   func(context.Context, time.Duration) (context.Context, context.CancelFunc)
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
	w.timeout = context.WithTimeout
	newID := func() string {
		w.ids++
		return "00000000-0000-4000-9000-" + strconv.Itoa(100000000000+w.ids)
	}
	now := func() time.Time { return w.now }
	folders := foldercap.New(foldercap.Dependencies{WithTimeout: w.within, Records: w, Roots: w, Browser: w, Connector: w, Authority: w,
		BuildID: strings.Repeat("a", 64), Home: "/farol-folders/home", Now: now, NewID: newID})
	return w, New(Dependencies{WithTimeout: w.within, Records: w, Browser: w, Edits: w, Journal: w, Folders: folders, Now: now, NewID: newID})
}

func (w *world) within(ctx context.Context, limit time.Duration) (context.Context, context.CancelFunc) {
	return w.timeout(ctx, limit)
}

// writes counts the changes that were asked of the settings.
func (w *world) writes() int {
	return w.called("add") + w.called("check") + w.called("bind") + w.called("verify") + w.called("withdraw")
}

// folders is the capability that s reads through.
func folders(s *Service) *foldercap.Capability { return s.deps.Folders.(*foldercap.Capability) }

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
		return connector.Recorded{Status: connector.RecordRefused, Code: err.Error(), Document: w.doc}
	}
	w.doc = next
	return connector.Recorded{Status: connector.RecordDone, Document: next}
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
		return connector.Recorded{Status: connector.RecordRefused, Code: "AUTHORITY_CHANGE_IN_PROGRESS", Document: w.doc}
	}
	return w.write("verify", settings.Ruled(func(s settings.State) (settings.Delta, error) { return settings.Verify(s, c.Command) }))
}

func (w *world) Withdraw(_ context.Context, o []settings.Observation, closed bool) connector.Recorded {
	if closed {
		w.note("withdraw")
		return connector.Recorded{Status: connector.RecordRefused, Code: "AUTHORITY_CHANGE_IN_PROGRESS", Document: w.doc}
	}
	return w.write("withdraw", settings.Withdrawal(o))
}

func (w *world) MarkUnknown(_ context.Context, workspaceID string) connector.Recorded {
	return w.write("uncertain", settings.Ruled(func(s settings.State) (settings.Delta, error) { return settings.MarkUnknown(s, workspaceID) }))
}

func (w *world) Read(context.Context, rules.Pending) (*capability.FolderRecorded, error) {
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
	saved := state.Folder(workspaceID)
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

func (w *world) Observe(context.Context, rules.Pending) (*capability.FolderOffer, error) {
	return w.offer("observe")
}

func (w *world) Acknowledge(context.Context, capability.FolderReceipt) error {
	w.note("ack")
	return w.ackFailed
}

// completed is an edit that wrote.
var completed = &capability.FolderOffer{Receipt: capability.FolderReceipt{ID: "1"}, OperationID: pendedA, WorkspaceID: folderA,
	Phase: "completed", Written: &rules.Written{RelativePath: "a.txt"}, Retention: "durable"}

func must[T any](t *testing.T) func(T, error) T {
	return func(value T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
}

func expect(t *testing.T, got connector.Outcome, status connector.RecordStatus, code string) {
	t.Helper()
	if got.Status != status || got.Code != code {
		t.Fatalf("answered %d %q, want %d %q", got.Status, got.Code, status, code)
	}
}

// limited fails a record write whose context the caller can end or which has no
// time limit.
type limited struct {
	*world
	writes map[string]bool
}

func (l limited) seen(ctx context.Context, kind string) {
	l.t.Helper()
	l.writes[kind] = true
	if _, bounded := ctx.Deadline(); !bounded || ctx.Err() != nil {
		l.t.Error(kind, "was written under", ctx.Err(), bounded)
	}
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
	writes := map[string]bool{}
	over := func(document string) (*world, *Service) {
		w, s := opened(t, document)
		s.deps.Records = limited{w, writes}
		return w, s
	}
	w, s := over("legacy")
	w.journal = &capability.FolderRecorded{Phase: "prepared"}
	_, _ = s.Observe(context.Background(), ObserveQuery{OperationID: pendedA})
	_, _ = s.Acknowledge(context.Background(), AcknowledgeCommand{OperationID: pendedA})
	w, s = over("write")
	w.offered = completed
	_, _ = s.Apply(ended, ApplyCommand{OperationID: previewed(t, s), OldText: "a", NewText: "b"})
	for _, kind := range []string{"uncertain", "clear", "release"} {
		if !writes[kind] {
			t.Error(kind, "was not reached")
		}
	}
}

const hungRoot = "/farol-folders/a"

// expiring replaces the bound of a command's reads by one the test ends.
func expiring(w *world) <-chan context.CancelFunc {
	bounds := make(chan context.CancelFunc, 16)
	w.timeout = func(ctx context.Context, limit time.Duration) (context.Context, context.CancelFunc) {
		if limit != rules.ReadLimit {
			return context.WithTimeout(ctx, limit)
		}
		bounded, end := context.WithCancel(ctx)
		bounds <- end
		return bounded, end
	}
	return bounds
}

// receive fails the test instead of waiting for good.
func receive[T any](t *testing.T, from <-chan T, what string) (got T) {
	t.Helper()
	select {
	case got = <-from:
	case <-time.After(5 * time.Second):
		t.Fatal("no", what)
	}
	return got
}

// returned waits until the read of root that was left to run has returned.
func returned(t *testing.T, s *Service, root string) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); s.deps.Folders.Hangs(root); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no return of the read")
		}
	}
}

// onFirst hangs the first read of a folder that is made.
func (w *world) onFirst(entered, mounted chan struct{}) {
	first := true
	w.during = func() {
		if first {
			first = false
			entered <- struct{}{}
			<-mounted
		}
	}
}

func checkOf(t *testing.T, s *Service) connector.Outcome {
	return must[*capability.FolderCheckResult](t)(folders(s).Check(context.Background(), capability.FolderCheckCommand{WorkspaceID: folderA})).Outcome
}

func TestEveryCommandAnswersAtItsBound(t *testing.T) {
	ctx := context.Background()
	refusal := func(code string) connector.Outcome {
		return connector.Outcome{Status: connector.RecordRefused, Code: code}
	}
	for _, one := range []struct {
		name, document, root string
		hang                 func(w *world, entered, mounted chan struct{})
		run                  func(*testing.T, *world, *Service) connector.Outcome
		late, next           connector.Outcome
	}{
		{"list", "ready", hungRoot, (*world).onFirst,
			func(t *testing.T, _ *world, s *Service) connector.Outcome {
				return must[*ListResult](t)(s.List(ctx, ListQuery{WorkspaceID: folderA})).Outcome
			}, refusal(rules.CodeReadFailed), refusal(rules.CodeReadFailed)},
		{"search", "ready", hungRoot, (*world).onFirst,
			func(t *testing.T, _ *world, s *Service) connector.Outcome {
				return must[*SearchResult](t)(s.Search(ctx, SearchQuery{WorkspaceID: folderA, Pattern: "x"})).Outcome
			}, refusal(rules.CodeReadFailed), refusal(rules.CodeReadFailed)},
		{"preview", "write", hungRoot, (*world).onFirst,
			func(t *testing.T, _ *world, s *Service) connector.Outcome {
				admitted := must[*PrepareResult](t)(s.Prepare(ctx, PrepareCommand{WorkspaceID: folderA}))
				expect(t, admitted.Outcome, connector.RecordDone, "")
				return must[*PreviewResult](t)(s.Preview(ctx, PreviewCommand{WorkspaceID: folderA, Answer: rules.PickChosen,
					Path: admitted.Root + "/a.txt"})).Outcome
			}, refusal(rules.CodeReadFailed), refusal(rules.CodeReadFailed)},
	} {
		t.Run(one.name, func(t *testing.T) {
			w, s := opened(t, one.document)
			bounds := expiring(w)
			entered, mounted := make(chan struct{}, 16), make(chan struct{})
			release := func() {
				if mounted != nil {
					close(mounted)
					mounted = nil
				}
			}
			defer release()
			one.hang(w, entered, mounted)
			before := w.doc
			run := func() <-chan connector.Outcome {
				answered := make(chan connector.Outcome, 1)
				go func() { answered <- one.run(t, w, s) }()
				return answered
			}

			first := run()
			receive(t, entered, "read")
			receive(t, bounds, "bound")()
			if got := receive(t, first, "answer at the bound"); got != one.late {
				t.Fatal(got)
			}
			if !s.deps.Folders.Hangs(one.root) {
				t.Fatal("not hung")
			}

			// The same root is refused at once: no bound of it has to end, and
			// nothing is read.
			reads, looks := len(w.calls), w.looked.Load()
			if got := receive(t, run(), "refusal at once"); got != one.next {
				t.Fatal(got)
			}
			if len(w.calls) != reads || w.looked.Load() != looks {
				t.Fatal("read again", w.calls, w.looked.Load())
			}

			release()
			returned(t, s, one.root)
			if w.writes() != 0 || w.doc != before || s.preview != nil {
				t.Fatal("the late result was used", w.calls)
			}
			if got := receive(t, run(), "answer once it returned"); got.Status != connector.RecordDone {
				t.Fatal(got)
			}
		})
	}
}

// Reads of one root that are within their bound do not refuse each other.
func TestOnlyAReadThatWasGivenUpRefusesTheNext(t *testing.T) {
	ctx := context.Background()
	w, s := opened(t, "ready")
	entered, mounted := make(chan struct{}, 1), make(chan struct{})
	w.onFirst(entered, mounted)
	first := make(chan connector.Outcome, 1)
	go func() { first <- checkOf(t, s) }()
	receive(t, entered, "read")
	expect(t, must[*ListResult](t)(s.List(ctx, ListQuery{WorkspaceID: folderA})).Outcome, connector.RecordDone, "")
	close(mounted)
	if got := receive(t, first, "answer"); got.Status != connector.RecordDone {
		t.Fatal(got)
	}
}

// An edit is not sent into a root whose read still hangs.
func TestNoEditIsSentIntoARootThatHangs(t *testing.T) {
	ctx := context.Background()
	w, s := opened(t, "write")
	w.offered = completed
	id := previewed(t, s)
	bounds := expiring(w)
	entered, mounted := make(chan struct{}, 1), make(chan struct{})
	w.onFirst(entered, mounted)
	listed := make(chan connector.Outcome, 1)
	go func() { listed <- must[*ListResult](t)(s.List(ctx, ListQuery{WorkspaceID: folderA})).Outcome }()
	receive(t, entered, "read")
	receive(t, bounds, "bound")()
	receive(t, listed, "answer")
	expect(t, apply(t, s, id).Outcome, connector.RecordRefused, rules.CodeMutationFailed)
	if w.called("edit") != 0 || w.called("release") != 0 || s.editing {
		t.Fatal("sent or held", w.calls, s.editing)
	}
	close(mounted)
	returned(t, s, hungRoot)
	// The refusal consumed the preview.
	expect(t, apply(t, s, id).Outcome, connector.RecordRefused, rules.CodePreviewNotFound)
	w.timeout = context.WithTimeout
	expect(t, apply(t, s, previewed(t, s)).Outcome, connector.RecordDone, "")
	if w.called("edit") != 1 {
		t.Fatal(w.calls)
	}
}

// previewed prepares and chooses one file of folder A.
func previewed(t *testing.T, s *Service) string {
	t.Helper()
	ctx := context.Background()
	admitted := must[*PrepareResult](t)(s.Prepare(ctx, PrepareCommand{WorkspaceID: folderA}))
	expect(t, admitted.Outcome, connector.RecordDone, "")
	result := must[*PreviewResult](t)(s.Preview(ctx, PreviewCommand{WorkspaceID: folderA, Answer: rules.PickChosen, Path: admitted.Root + "/a.txt"}))
	expect(t, result.Outcome, connector.RecordDone, "")
	return result.Preview.OperationID
}

func apply(t *testing.T, s *Service, id string) *ApplyResult {
	t.Helper()
	return must[*ApplyResult](t)(s.Apply(context.Background(), ApplyCommand{OperationID: id, OldText: "a", NewText: "b"}))
}

func TestOnlyAVerifiedFolderIsRead(t *testing.T) {
	ctx := context.Background()
	w, s := opened(t, "ready")
	for id, code := range map[string]string{"absent": rules.CodeNotFound, folderC: rules.CodeUnverified} {
		expect(t, must[*ListResult](t)(s.List(ctx, ListQuery{WorkspaceID: id})).Outcome, connector.RecordRefused, code)
		expect(t, must[*SearchResult](t)(s.Search(ctx, SearchQuery{WorkspaceID: id})).Outcome, connector.RecordRefused, code)
	}
	if len(w.calls) != 0 {
		t.Fatal(w.calls)
	}
	list := must[*ListResult](t)(s.List(ctx, ListQuery{WorkspaceID: folderA, RelativePath: "."}))
	found := must[*SearchResult](t)(s.Search(ctx, SearchQuery{WorkspaceID: folderA, RelativePath: ".", Pattern: "x"}))
	if len(list.Entries) != 1 || len(found.Matches) != 1 {
		t.Fatal(list.Code, found.Code)
	}
}

// Only a record that may have taken effect holds its acknowledgement back.
func TestASettledHistoricalRecordNeedsNoMark(t *testing.T) {
	for name, record := range map[string]*capability.FolderRecorded{
		"never admitted": nil, "failed": {Phase: "failed", Failure: "WORKSPACE_MUTATION_CONFLICT"},
	} {
		w, s := opened(t, "legacy")
		w.journal = record
		got := must[*AcknowledgeResult](t)(s.Acknowledge(context.Background(), AcknowledgeCommand{OperationID: pendedA})).Outcome
		if got.Status != connector.RecordDone || w.doc.Flag(marked) {
			t.Error(name, got, w.calls)
		}
	}
}
