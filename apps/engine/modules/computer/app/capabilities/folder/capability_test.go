package folder

import (
	"context"
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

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
}

// opened is one saved document of the recorded rows: ready, write, twin,
// pending or legacy.
func opened(t *testing.T, name string) (*world, *Capability) {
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
	return w, New(Dependencies{WithTimeout: context.WithTimeout, Records: w, Roots: w, Browser: w, Connector: w, Authority: w, Facts: func() rules.Facts { return rules.Facts{} },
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

func verify(t *testing.T, s *Capability, asked authority.Verification, facts ...rules.Facts) connector.AuthorityVerified {
	t.Helper()
	var held rules.Facts
	for _, one := range facts {
		held = one
	}
	return must[connector.AuthorityVerified](t)(s.Verify(context.Background(), held, asked))
}

func withdraw(t *testing.T, s *Capability, facts rules.Facts) connector.LaunchWithdrawal {
	t.Helper()
	s.deps.Facts = func() rules.Facts { return facts }
	return s.Withdraw(context.Background())
}

func TestEveryRecordWriteIsDetachedAndBounded(t *testing.T) {
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	present, leave := context.WithCancel(context.Background())
	defer leave()
	writes := map[string]bool{}
	over := func(document string) (*world, *Capability) {
		w, s := opened(t, document)
		s.deps.Records = limited{w, writes, leave}
		return w, s
	}
	_, s := over("ready")
	_, _ = s.Verify(ended, rules.Facts{}, authority.Verification{WorkspaceID: folderA})
	_, _ = s.Check(ended, capability.FolderCheckCommand{WorkspaceID: folderA})
	_, _ = s.Verify(ended, rules.Facts{}, authority.Verification{WorkspaceID: "00000000-0000-4000-8000-00000000000b"})
	w, s := over("ready")
	delete(w.disk, "/farol-folders/a")
	s.Withdraw(present)
	w, s = over("ready")
	picked := must[*PickResult](t)(s.Pick(context.Background(), PickCommand{Picked: rules.Picked{Answer: rules.PickChosen, Root: "/farol-folders/c",
		Label: "c", Identity: w.disk["/farol-folders/c"]}}))
	_, _ = s.Add(ended, rules.Facts{}, authority.Addition{SelectionID: picked.SelectionID})
	for _, kind := range []string{"add", "check", "bind", "verify", "withdraw"} {
		if !writes[kind] {
			t.Error(kind, "was not reached")
		}
	}
}

const hungRoot = "/farol-folders/a"

// expiring replaces the bound of a command's reads by one the test ends.
func expiring(s *Capability) <-chan context.CancelFunc {
	bounds := make(chan context.CancelFunc, 16)
	s.deps.WithTimeout = func(ctx context.Context, limit time.Duration) (context.Context, context.CancelFunc) {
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

// returned waits until every read that was left to run has returned.
func returned(t *testing.T, s *Capability) {
	t.Helper()
	s.mu.lock()
	var left []*reading
	for r := range s.left {
		left = append(left, r)
	}
	s.mu.unlock()
	for _, r := range left {
		receive(t, r.over, "return of the read")
	}
}

// taken counts the claims of the connector's slot that were not given back.
type taken struct{ held int }

func (s *taken) Check() (func(), bool) {
	s.held++
	return func() { s.held-- }, true
}

func (s *taken) Send() (func(), bool) { return s.Check() }

func (s *taken) Hold(func()) (func(), bool) { return s.Check() }

// writes counts the changes that were asked of the settings.
func (w *world) writes() int {
	return w.called("add") + w.called("check") + w.called("bind") + w.called("verify") + w.called("withdraw")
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

func (w *world) onMeasurement(entered, mounted chan struct{}) {
	w.entered, w.hung = entered, map[string]chan struct{}{hungRoot: mounted}
}

func checkOf(t *testing.T, s *Capability) connector.Outcome {
	return must[*capability.FolderCheckResult](t)(s.Check(context.Background(), capability.FolderCheckCommand{WorkspaceID: folderA})).Outcome
}

func verifyOf(t *testing.T, s *Capability) connector.Outcome {
	return verify(t, s, authority.Verification{WorkspaceID: folderA}).Outcome()
}

func TestEveryCommandAnswersAtItsBound(t *testing.T) {
	ctx := context.Background()
	refusal := func(code string) connector.Outcome {
		return connector.Outcome{Status: connector.RecordRefused, Code: code}
	}
	lost := connector.Outcome{Status: connector.RecordUnknown, Code: rules.CodeReadFailed}
	for _, one := range []struct {
		name, document, root string
		hang                 func(w *world, entered, mounted chan struct{})
		run                  func(*testing.T, *world, *Capability) connector.Outcome
		late, next           connector.Outcome
	}{
		{"add", "ready", "/farol-folders/c",
			func(w *world, entered, mounted chan struct{}) {
				w.entered, w.hung = entered, map[string]chan struct{}{"/farol-folders/c": mounted}
			},
			func(t *testing.T, w *world, s *Capability) connector.Outcome {
				picked := must[*PickResult](t)(s.Pick(ctx, PickCommand{Picked: rules.Picked{Answer: rules.PickChosen, Root: "/farol-folders/c",
					Label: "c", Identity: w.disk["/farol-folders/c"]}}))
				return must[capability.AuthorityAdded](t)(s.Add(ctx, rules.Facts{}, authority.Addition{SelectionID: picked.SelectionID})).Outcome()
			}, refusal(rules.CodeRootChanged), refusal(rules.CodeRootChanged)},
		{"check while measuring", "ready", hungRoot, (*world).onMeasurement,
			func(t *testing.T, _ *world, s *Capability) connector.Outcome { return checkOf(t, s) },
			refusal(rules.CodeReadFailed), refusal(rules.CodeReadFailed)},
		{"check while inspecting", "ready", hungRoot, (*world).onFirst,
			func(t *testing.T, _ *world, s *Capability) connector.Outcome { return checkOf(t, s) },
			lost, refusal(rules.CodeReadFailed)},
		{"check while measuring again", "ready", hungRoot,
			func(w *world, entered, mounted chan struct{}) {
				w.during = func() { w.onMeasurement(entered, mounted) }
			},
			func(t *testing.T, _ *world, s *Capability) connector.Outcome { return checkOf(t, s) },
			refusal(rules.CodeReadFailed), refusal(rules.CodeReadFailed)},
		{"verify while measuring", "ready", hungRoot, (*world).onMeasurement,
			func(t *testing.T, _ *world, s *Capability) connector.Outcome { return verifyOf(t, s) },
			refusal(rules.CodeVerification), refusal(rules.CodeVerification)},
		{"verify while inspecting", "ready", hungRoot, (*world).onFirst,
			func(t *testing.T, _ *world, s *Capability) connector.Outcome { return verifyOf(t, s) },
			lost, refusal(rules.CodeVerification)},
		{"verify while measuring again", "ready", hungRoot,
			func(w *world, entered, mounted chan struct{}) {
				w.during = func() { w.onMeasurement(entered, mounted) }
			},
			func(t *testing.T, _ *world, s *Capability) connector.Outcome { return verifyOf(t, s) },
			refusal(rules.CodeVerification), refusal(rules.CodeVerification)},
	} {
		t.Run(one.name, func(t *testing.T) {
			w, s := opened(t, one.document)
			slot := &taken{}
			s.deps.Slot = slot
			bounds := expiring(s)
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
			s.mu.lock()
			hung := s.hangs(one.root)
			s.mu.unlock()
			if !hung || slot.held != 0 {
				t.Fatal("hung", hung, "held", slot.held)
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
			returned(t, s)
			if w.writes() != 0 || w.doc != before {
				t.Fatal("the late result was used", w.calls)
			}
			if got := receive(t, run(), "answer once it returned"); got.Status != connector.RecordDone {
				t.Fatal(got)
			}
		})
	}
}

// A read that is given up is told to end, so that nothing below it renews an
// approval for it.
func TestAReadThatIsGivenUpIsToldToEnd(t *testing.T) {
	w, s := opened(t, "ready")
	bounds := expiring(s)
	entered, mounted := make(chan struct{}, 1), make(chan struct{})
	defer close(mounted)
	w.onFirst(entered, mounted)
	answered := make(chan connector.Outcome, 1)
	go func() { answered <- checkOf(t, s) }()
	receive(t, entered, "read")
	if w.told.Err() != nil {
		t.Fatal("ended before its bound")
	}
	receive(t, bounds, "bound")()
	receive(t, answered, "answer")
	if w.told.Err() == nil {
		t.Fatal("still running for its command")
	}
}

// Another read of the root can be given up between a measurement and its
// inspection. The inspection is then not begun: nothing was renewed, so the
// answer is a refusal and nothing is recorded.
func TestAnInspectionThatIsNotBegunRecordsNothing(t *testing.T) {
	w, s := opened(t, "ready")
	other := &reading{root: hungRoot, over: make(chan struct{})}
	mark := func() {
		s.mu.lock()
		defer s.mu.unlock()
		s.left[other] = true
	}
	s.deps.Roots = marking{w, mark}
	expect(t, checkOf(t, s), connector.RecordRefused, rules.CodeReadFailed)
	delete(s.left, other)
	result := verify(t, s, authority.Verification{WorkspaceID: folderA})
	expect(t, result.Outcome(), connector.RecordRefused, rules.CodeVerification)
	if !result.Unread || len(w.calls) != 0 {
		t.Fatal(result.Unread, w.calls)
	}
}

// marking runs mark as a root is measured.
type marking struct {
	*world
	mark func()
}

func (m marking) Identity(root string) (authority.RootIdentity, error) {
	m.mark()
	return m.world.Identity(root)
}

// The launch check and the commands keep one account of what hangs.
func TestTheLaunchCheckAndACommandShareWhatHangs(t *testing.T) {
	w, s := opened(t, "ready")
	bounds := expiring(s)
	entered, mounted := make(chan struct{}, 4), make(chan struct{})
	defer close(mounted)
	w.onFirst(entered, mounted)
	answered := make(chan connector.Outcome, 1)
	go func() { answered <- checkOf(t, s) }()
	receive(t, entered, "read")
	receive(t, bounds, "bound")()
	receive(t, answered, "answer")
	// Beside a command's read the launch check looks at the root no more and
	// does not wait for it.
	w.onMeasurement(entered, mounted)
	result := withdraw(t, s, rules.Facts{})
	if !result.Settled || len(result.Unmeasured) != 1 || result.Unmeasured[0] != folderA || w.looked.Load() != 0 {
		t.Fatal(result.Unmeasured, w.looked.Load())
	}
	receive(t, bounds, "bound of the launch check")

	// A look of the launch check that was given up refuses a command.
	w, s = opened(t, "ready")
	bounds = expiring(s)
	w.onMeasurement(entered, mounted)
	waited := make(chan connector.LaunchWithdrawal, 1)
	go func() { waited <- withdraw(t, s, rules.Facts{}) }()
	receive(t, entered, "look")
	receive(t, bounds, "bound")()
	receive(t, waited, "launch check")
	expect(t, checkOf(t, s), connector.RecordRefused, rules.CodeReadFailed)
	if w.looked.Load() != 1 || w.called("withdraw") != 0 {
		t.Fatal(w.looked.Load(), w.calls)
	}
}
