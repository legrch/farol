package execution

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	executionapp "github.com/legrch/farol/apps/engine/modules/release/app/services/execution"
	inputapp "github.com/legrch/farol/apps/engine/modules/release/app/services/input"
	"github.com/legrch/farol/apps/engine/modules/release/app/services/recovery"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/identity"
	inputnative "github.com/legrch/farol/apps/engine/modules/release/infra/native/input"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/protocol"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/route"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/tree"
	"github.com/legrch/farol/apps/engine/modules/release/infra/repos/codec"
	"github.com/legrch/farol/apps/engine/modules/release/infra/repos/journal"
	"github.com/legrch/farol/apps/engine/modules/release/infra/repos/rejection"
	"golang.org/x/sys/unix"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	stdruntime "runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// Native filesystem primitives are real, disposable Darwin/Linux operations.
// The route/admission/journal seams are symbolic and prove no installed helper,
// package, live lease/slot, startup acceptance, or production cutover.
type testJournal struct {
	view   release.JournalView
	read   func(context.Context) (*release.JournalView, error)
	writes int
	closed bool
}

func (j *testJournal) Read(ctx context.Context) (*release.JournalView, error) {
	return j.ReadHelper(ctx)
}
func (j *testJournal) ReadHelper(ctx context.Context) (*release.JournalView, error) {
	if j.read != nil {
		return j.read(ctx)
	}
	v, value := j.view, *j.view.Value
	v.Value = &value
	return &v, nil
}
func (j *testJournal) CompareAndSwap(_ context.Context, revision string, value release.Journal) (*release.JournalView, error) {
	if revision != j.view.Revision {
		return nil, release.JournalConflict
	}
	j.writes++
	j.view = release.JournalView{Value: &value, Revision: strings.Repeat("b", 64)}
	return &j.view, nil
}
func (j *testJournal) Close() error { j.closed = true; return nil }

type fixture struct {
	config          Config
	journal         *testJournal
	apps, operation string
	unknown         error
	mu              sync.Mutex
	routes          func(context.Context) error
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func requireNativeRename(t *testing.T, err error) {
	t.Helper()
	if f, ok := err.(*release.HelperRecoveryFailure); ok && f != nil && f.Code == "rename_unsupported" && !f.Internal && !f.Uncertain {
		t.Skip("production native rename is unsupported on this host; no move qualification")
	}
	must(t, err)
}
func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{apps: filepath.Join(t.TempDir(), "Applications"), operation: filepath.Join(t.TempDir(), "operation"), routes: func(c context.Context) error { return c.Err() }}
	open := func(path string) (*os.File, route.Identity) {
		must(t, os.Mkdir(path, 0700))
		p, err := os.Open(path)
		must(t, err)
		t.Cleanup(func() {
			if err := p.Close(); err != nil && !errors.Is(err, os.ErrClosed) {
				t.Error(err)
			}
		})
		var s unix.Stat_t
		raw, err := p.SyscallConn()
		must(t, err)
		must(t, raw.Control(func(fd uintptr) { err = unix.Fstat(int(fd), &s) }))
		must(t, err)
		i := snapshot(entryState{present: true, stat: s}).Identity
		return p, route.Identity{Device: i.Device, Inode: i.Inode}
	}
	app, ai := open(f.apps)
	op, oi := open(f.operation)
	r := release.HelperRequest{OperationID: strings.Repeat("e", 32), Source: release.HelperBuild{Digest: strings.Repeat("a", 64), Version: "1.2.3-preview.4", BuildID: strings.Repeat("a", 64)}, Target: release.HelperBuild{Digest: strings.Repeat("c", 64), Version: "1.2.4-preview.4", BuildID: strings.Repeat("d", 64)}}
	v := release.Journal{Operation: operation(r), Phase: "prepared"}
	f.journal = &testJournal{view: release.JournalView{Value: &v, Revision: strings.Repeat("a", 64)}}
	f.config = Config{Request: r, Journal: f.journal, Files: route.Files{Applications: app, ApplicationsIdentity: ai, Operation: op, OperationIdentity: oi}, Until: time.Now().Add(time.Minute), Reverify: func(c context.Context, got release.HelperRequest) error {
		if got.OperationID != r.OperationID {
			return errors.New("request mismatch")
		}
		return c.Err()
	}, verifyExecutables: func(context.Context, time.Time, string) error { return nil }, Unknown: func() error { f.mu.Lock(); defer f.mu.Unlock(); return f.unknown }, RetainUnknown: func(e error) { f.mu.Lock(); defer f.mu.Unlock(); f.unknown = errors.Join(f.unknown, e) }}
	return f
}
func (f *fixture) with(ctx context.Context, fn func(client.HelperRecoveryRuntime) error) error {
	return with(ctx, f.config, f.routes, fn)
}
func classified(t *testing.T, err error, code string, unknown bool) {
	t.Helper()
	var f *release.HelperRecoveryFailure
	if !errors.As(err, &f) || f.Code != code || f.Uncertain != unknown {
		t.Fatalf("classification want %s unknown=%v got %#v", code, unknown, err)
	}
}

func TestProductionRequiresActualLiveBorrow(t *testing.T) {
	f := newFixture(t)
	called := false
	err := With(context.Background(), f.config, func(client.HelperRecoveryRuntime) error { called = true; return nil })
	if err == nil || called {
		t.Fatal("raw descriptors substituted for actual route scope")
	}
	if f.journal.closed || f.journal.writes != 0 {
		t.Fatal("borrow refusal changed journal")
	}
}
func TestReadWriteJournalCopiesAndScope(t *testing.T) {
	f := newFixture(t)
	var kept client.HelperRecoveryRuntime
	must(t, f.with(context.Background(), func(r client.HelperRecoveryRuntime) error {
		kept = r
		phase, err := r.ReadPhase(context.Background())
		must(t, err)
		if phase != "prepared" {
			t.Fatal(phase)
		}
		// Mutating adapter-owned projection cannot replace runtime's CAS witness.
		f.journal.view.Value.Phase = "verified"
		return r.WritePhase(context.Background(), "predecessor_saved")
	}))
	if f.journal.writes != 1 || f.journal.closed {
		t.Fatal("journal ownership/persistence changed")
	}
	classified(t, kept.Fence(context.Background()), "runtime_closed", false)
	for _, p := range []*os.File{f.config.Files.Applications, f.config.Files.Operation} {
		_, err := p.Stat()
		must(t, err)
	}
}
func TestCopiesAndPanicDoNotExtendScope(t *testing.T) {
	f := newFixture(t)
	var kept client.HelperRecoveryRuntime
	func() {
		defer func() {
			if recover() == nil {
				t.Error("panic disappeared")
			}
		}()
		_ = f.with(context.Background(), func(r client.HelperRecoveryRuntime) error { kept = r; panic("test callback") })
	}()
	classified(t, kept.Fence(context.Background()), "runtime_closed", false)
}

func TestRequestPointersCannotChangeOwnerBinding(t *testing.T) {
	f := newFixture(t)
	location := "legacy"
	identity := release.HelperIdentity{Device: "1", Inode: "2"}
	f.config.Request.InstallLocation = &location
	f.config.Request.LeaseIdentity = &identity
	f.config.Reverify = func(_ context.Context, r release.HelperRequest) error {
		if *r.InstallLocation != "legacy" || *r.LeaseIdentity != (release.HelperIdentity{Device: "1", Inode: "2"}) {
			return errors.New("request alias changed binding")
		}
		*r.InstallLocation = "shared"
		r.LeaseIdentity.Inode = "99"
		return nil
	}
	must(t, f.with(context.Background(), func(r client.HelperRecoveryRuntime) error {
		location = "shared"
		identity.Inode = "88"
		return r.Fence(context.Background())
	}))
}

func TestWithJoinsAnAlreadyRunningMethodBeforeScopeEnds(t *testing.T) {
	f := newFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	entered, drain, callbackReturned := make(chan struct{}), make(chan struct{}), make(chan struct{})
	f.journal.read = func(context.Context) (*release.JournalView, error) {
		close(entered)
		<-drain
		return &f.journal.view, nil
	}
	method, done := make(chan error, 1), make(chan error, 1)
	go func() {
		done <- f.with(ctx, func(r client.HelperRecoveryRuntime) error {
			go func() { _, err := r.ReadPhase(context.Background()); method <- err }()
			<-entered
			close(callbackReturned)
			return nil
		})
	}()
	<-callbackReturned
	cancel()
	select {
	case <-done:
		t.Fatal("scope ended before already running native method returned")
	default:
	}
	close(drain)
	if !errors.Is(<-method, context.Canceled) || !errors.Is(<-done, context.Canceled) {
		t.Fatal("scope/method cancellation lost")
	}
	if f.journal.closed {
		t.Fatal("borrowed journal was closed")
	}
}

type laggingContext struct {
	context.Context
	until time.Time
}

func (c laggingContext) Deadline() (time.Time, bool) { return c.until, true }
func TestOriginalDeadlineNoLateReadAndActualReturn(t *testing.T) {
	for _, kind := range []string{"deadline", "cancel", "opaque-deadline"} {
		t.Run(kind, func(t *testing.T) {
			f := newFixture(t)
			entered, drain := make(chan struct{}), make(chan struct{})
			var active atomic.Bool
			until := time.Now().Add(100 * time.Millisecond)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if kind != "cancel" {
				ctx = laggingContext{Context: context.Background(), until: until}
			}
			opaque := errors.New("private native query cause")
			f.journal.read = func(context.Context) (*release.JournalView, error) {
				active.Store(true)
				close(entered)
				<-drain
				active.Store(false)
				if kind == "opaque-deadline" {
					return nil, opaque
				}
				return &f.journal.view, nil
			}
			done := make(chan error, 1)
			go func() {
				done <- f.with(ctx, func(r client.HelperRecoveryRuntime) error {
					phase, err := r.ReadPhase(context.Background())
					if phase != "" {
						return errors.New("late phase success")
					}
					return err
				})
			}()
			<-entered
			if kind == "cancel" {
				cancel()
			} else {
				time.Sleep(time.Until(until) + time.Millisecond)
			}
			select {
			case <-done:
				t.Fatal("returned before actual query completion")
			default:
			}
			if !active.Load() {
				t.Fatal("fixture did not retain query")
			}
			close(drain)
			err := <-done
			if err == nil {
				t.Fatal("late read succeeded")
			}
			want := context.DeadlineExceeded
			if kind == "cancel" {
				want = context.Canceled
			}
			if !errors.Is(err, want) {
				t.Fatal("lost cancellation", err)
			}
			if kind == "opaque-deadline" {
				if !errors.Is(err, opaque) {
					t.Fatal("lost opaque query failure")
				}
				var failure *release.HelperRecoveryFailure
				if !errors.As(err, &failure) || !failure.Internal {
					t.Fatal("opaque failure downgraded")
				}
			}
			if f.journal.closed {
				t.Fatal("borrowed repository closed during cancellation")
			}
		})
	}
}
func TestNativeEntriesAndOneAttemptRename(t *testing.T) {
	f := newFixture(t)
	must(t, os.Mkdir(filepath.Join(f.operation, "staged.app"), 0700))
	must(t, os.WriteFile(filepath.Join(f.operation, "rejected-target.json"), []byte("preserved"), 0600))
	err := f.with(context.Background(), func(r client.HelperRecoveryRuntime) error {
		entries, err := r.Entries(context.Background())
		must(t, err)
		if entries.App.Present || !entries.Staged.Directory || !entries.Staged.OwnedByEffectiveUser || !entries.RejectedTarget.Present || entries.RejectedTarget.Directory {
			t.Fatal("incorrect fixed entry observation")
		}
		requireNativeRename(t, r.Rename(context.Background(), client.EntryStaged, client.EntryApp, entries.Staged.Identity))
		again, err := r.Entries(context.Background())
		must(t, err)
		if again.Staged.Present || again.App.Identity != entries.Staged.Identity {
			t.Fatal("rename readback differs")
		}
		classified(t, r.Rename(context.Background(), client.EntryStaged, client.EntryApp, entries.Staged.Identity), "recovery_attempt_unknown", true)
		return nil
	})
	classified(t, err, "recovery_attempt_unknown", true)
}
func TestUnknownEffectSurvivesNewRuntime(t *testing.T) {
	f := newFixture(t)
	must(t, os.Mkdir(filepath.Join(f.operation, "staged.app"), 0700))
	_ = f.with(context.Background(), func(r client.HelperRecoveryRuntime) error {
		e, err := r.Entries(context.Background())
		must(t, err)
		requireNativeRename(t, r.Rename(context.Background(), client.EntryStaged, client.EntryApp, e.Staged.Identity))
		return r.Rename(context.Background(), client.EntryStaged, client.EntryApp, e.Staged.Identity)
	})
	called := false
	err := f.with(context.Background(), func(client.HelperRecoveryRuntime) error { called = true; return nil })
	if err == nil || called || f.unknown == nil {
		t.Fatal("fresh runtime cleared original unknown")
	}
}
func treeFixture(t *testing.T, f *fixture) {
	t.Helper()
	base := filepath.Join(f.apps, "Farol.app")
	must(t, os.MkdirAll(filepath.Join(base, "Contents/Resources/app"), 0700))
	for _, p := range []struct{ from, to string }{{"oracle.xml", "Contents/Info.plist"}, {"oracle.json", "Contents/Resources/app/build-identity.json"}} {
		data, err := os.ReadFile(filepath.Join("..", "identity", "testdata", p.from))
		must(t, err)
		must(t, os.WriteFile(filepath.Join(base, p.to), data, 0600))
	}
}
func TestNativeTreePositiveNegativeAndErrors(t *testing.T) {
	f := newFixture(t)
	treeFixture(t, f)
	build := f.config.Request.Source
	build.Digest = "6fffca33b1a4831aecd152a758c4b819e7cc60a844afda73b906b874a8d3f6f3"
	must(t, f.with(context.Background(), func(r client.HelperRecoveryRuntime) error {
		match, err := r.MatchesTree(context.Background(), client.EntryApp, build)
		must(t, err)
		if !match {
			t.Fatal("original pinned tree did not match")
		}
		must(t, r.VerifyTree(context.Background(), client.EntryApp, build))
		for _, kind := range []string{"digest", "identity", "absent"} {
			bad := build
			entry := client.EntryApp
			switch kind {
			case "digest":
				bad.Digest = strings.Repeat("f", 64)
			case "identity":
				bad.Version = "2.0.0"
			case "absent":
				entry = client.EntryStaged
			}
			match, err := r.MatchesTree(context.Background(), entry, bad)
			must(t, err)
			if match {
				t.Fatal("negative observation matched", kind)
			}
		}
		bad := build
		bad.Digest = "unparsed"
		if match, err := r.MatchesTree(context.Background(), client.EntryApp, bad); err == nil || match {
			t.Fatal("invalid verifier input downgraded to negative match")
		}
		if match, err := r.MatchesTree(context.Background(), client.EntryRejectedTarget, build); err == nil || match {
			t.Fatal("record entry treated as tree")
		}
		return nil
	}))
}

// Composition coverage uses the actual journal repository and disposable native
// filesystem objects. Route, admission and lease authority remain symbolic; no
// live installed helper, accepted request/profile/package, startup permission,
// OS sleep, process exit or installation is established.
type compositionOwner struct {
	gate                      sync.Mutex
	request                   release.HelperRequest
	directory                 release.JournalDirectory
	unknown                   error
	verified, journalRetained int
	runtimeRetained           int
	verify                    func(context.Context) error
}

func (o *compositionOwner) JournalGate() release.StateGate { return &o.gate }

// Journal callbacks already run under this owner's borrowed gate.
func (o *compositionOwner) ReverifyJournal(ctx context.Context, op release.Operation, dir release.JournalDirectory) error {
	o.verified++
	if op != operation(o.request) || dir != o.directory || o.unknown != nil {
		return errors.New("symbolic journal ownership mismatch")
	}
	if o.verify != nil {
		return o.verify(ctx)
	}
	return ctx.Err()
}
func (o *compositionOwner) JournalUnknown(op release.Operation) bool {
	return op != operation(o.request) || o.unknown != nil
}
func (o *compositionOwner) RetainJournalUnknown(op release.Operation) {
	if op != operation(o.request) {
		panic("crossed symbolic operation owner")
	}
	o.journalRetained++
	o.unknown = errors.Join(o.unknown, release.JournalUnknown)
}
func (o *compositionOwner) reverify(ctx context.Context, request release.HelperRequest) error {
	o.gate.Lock()
	defer o.gate.Unlock()
	if !reflect.DeepEqual(request, o.request) || o.unknown != nil {
		return errors.New("symbolic runtime ownership mismatch")
	}
	return ctx.Err()
}
func (o *compositionOwner) retained() error {
	o.gate.Lock()
	defer o.gate.Unlock()
	return o.unknown
}
func (o *compositionOwner) retain(err error) {
	o.gate.Lock()
	defer o.gate.Unlock()
	o.runtimeRetained++
	o.unknown = errors.Join(o.unknown, err)
}

type compositionFixture struct {
	root, path string
	owner      *compositionOwner
	repo       *journal.Repo
	config     Config
}

func compositionIdentity(t *testing.T, file *os.File) route.Identity {
	t.Helper()
	var state unix.Stat_t
	raw, err := file.SyscallConn()
	must(t, err)
	must(t, raw.Control(func(fd uintptr) { err = unix.Fstat(int(fd), &state) }))
	must(t, err)
	id := snapshot(entryState{present: true, stat: state}).Identity
	return route.Identity{Device: id.Device, Inode: id.Inode}
}

func newCompositionFixture(t *testing.T) *compositionFixture {
	t.Helper()
	return newCompositionFixtureAt(t, t.TempDir())
}

func newCompositionFixtureAt(t *testing.T, directory string, canonicalHome ...bool) *compositionFixture {
	t.Helper()
	root, err := filepath.EvalSymlinks(directory)
	must(t, err)
	must(t, os.Chmod(root, 0700))
	request := release.HelperRequest{OperationID: strings.Repeat("e", 32),
		Source: release.HelperBuild{Digest: strings.Repeat("a", 64), Version: "1.2.3-preview.4", BuildID: strings.Repeat("b", 64)},
		Target: release.HelperBuild{Digest: strings.Repeat("c", 64), Version: "1.2.4-preview.4", BuildID: strings.Repeat("d", 64)}}
	parent := filepath.Join(root, "operations")
	if len(canonicalHome) == 1 && canonicalHome[0] {
		parent = filepath.Join(root, "Library/Application Support/io.github.legrch.farol/installed-updates")
	}
	path := filepath.Join(parent, request.OperationID)
	apps := filepath.Join(root, "Applications")
	for _, dir := range []string{parent, path, apps} {
		must(t, os.MkdirAll(dir, 0700))
	}
	open := func(path string) *os.File {
		file, err := os.Open(path)
		must(t, err)
		t.Cleanup(func() { must(t, file.Close()) })
		return file
	}
	app, op, anchor := open(apps), open(path), open(parent)
	ai, oi, pi := compositionIdentity(t, app), compositionIdentity(t, op), compositionIdentity(t, anchor)
	owner := &compositionOwner{request: request, directory: release.JournalDirectory{
		Device: oi.Device, Inode: oi.Inode, ParentDevice: pi.Device, ParentInode: pi.Inode}}
	f := &compositionFixture{root: root, path: path, owner: owner}
	f.repo = f.open(t)
	f.config = Config{Request: request, Files: route.Files{
		Applications: app, ApplicationsIdentity: ai, Operation: op, OperationIdentity: oi},
		Journal: f.repo, Until: time.Now().Add(time.Minute), Reverify: owner.reverify,
		verifyExecutables: func(context.Context, time.Time, string) error { return nil },
		Unknown:           owner.retained, RetainUnknown: owner.retain}
	return f
}

func (f *compositionFixture) open(t *testing.T) *journal.Repo {
	t.Helper()
	r, err := journal.New(context.Background(), f.path, operation(f.owner.request), f.owner)
	must(t, err)
	t.Cleanup(func() { must(t, r.Close()) })
	return r
}
func (f *compositionFixture) with(ctx context.Context, fn func(client.HelperRecoveryRuntime) error) error {
	// This private route seam grants only symbolic authority to disposable files.
	return with(ctx, f.config, func(ctx context.Context) error { return ctx.Err() }, fn)
}
func (f *compositionFixture) record(phase string) codec.Journal {
	r := f.owner.request
	build := func(b release.HelperBuild) codec.Build {
		return codec.Build{Digest: b.Digest, Version: b.Version, BuildID: b.BuildID}
	}
	return codec.Journal{Schema: "farol.installed-update-journal/1", Operation: codec.Operation{
		ID: r.OperationID, Source: build(r.Source), Target: build(r.Target)}, Phase: phase}
}
func (f *compositionFixture) encoded(t *testing.T, phase string) []byte {
	t.Helper()
	data, err := codec.EncodeJournal(f.record(phase))
	must(t, err)
	return data
}
func (f *compositionFixture) put(t *testing.T, data []byte) {
	t.Helper()
	must(t, os.WriteFile(filepath.Join(f.path, "journal.json"), data, 0600))
}
func (f *compositionFixture) physical(t *testing.T, repo *journal.Repo, phase string) *release.JournalView {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(f.path, "journal.json"))
	must(t, err)
	decoded, err := codec.DecodeJournal(data, f.record(phase).Operation)
	must(t, err)
	if decoded.Domain() != f.record(phase).Domain() {
		t.Fatal("physical decoded phase or operation differs")
	}
	view, err := repo.Read(context.Background())
	must(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	helper, err := repo.ReadHelper(ctx)
	must(t, err)
	value := decoded.Domain()
	if view == nil || view.Value == nil || *view.Value != value || len(view.Revision) != 64 || !reflect.DeepEqual(view, helper) {
		t.Fatal("generic/helper physical value or revision differs")
	}
	// A phase/revision readback supplies no missing recovery observation.
	if release.Assess(release.Observation{Operation: value.Operation, Journal: &value}).Kind != release.Unresolved {
		t.Fatal("journal readback invented recovery acceptance")
	}
	return view
}
func (f *compositionFixture) borrowed(t *testing.T) {
	t.Helper()
	for _, file := range []*os.File{f.config.Files.Applications, f.config.Files.Operation} {
		_, err := file.Stat()
		must(t, err)
	}
}

type compositionObject struct {
	stat unix.Stat_t
	data []byte
}

func compositionSnapshot(t *testing.T, root string) map[string]compositionObject {
	t.Helper()
	objects := make(map[string]compositionObject)
	must(t, filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		var object compositionObject
		if err := unix.Lstat(path, &object.stat); err != nil {
			return err
		}
		if !entry.IsDir() {
			object.data, err = os.ReadFile(path)
			if err != nil {
				return err
			}
		}
		objects[path] = object
		return nil
	}))
	return objects
}
func (f *compositionFixture) unchanged(t *testing.T, before map[string]compositionObject) {
	t.Helper()
	after := compositionSnapshot(t, f.root)
	if len(before) != len(after) {
		t.Fatal("namespace changed, including temporary journal entries")
	}
	for path, old := range before {
		now, ok := after[path]
		if !ok || !sameMetadata(old.stat, now.stat) || !bytes.Equal(old.data, now.data) {
			t.Fatalf("bytes or mutation-sensitive metadata changed: %s", path)
		}
	}
	f.borrowed(t)
}

func TestCompositionJournalReadAndCAS(t *testing.T) {
	f := newCompositionFixture(t)
	f.put(t, f.encoded(t, "prepared"))
	before := f.physical(t, f.repo, "prepared")
	must(t, f.with(context.Background(), func(r client.HelperRecoveryRuntime) error {
		phase, err := r.ReadPhase(context.Background())
		must(t, err)
		if phase != "prepared" {
			t.Fatal("encoded phase not read")
		}
		must(t, r.WritePhase(context.Background(), "predecessor_saved"))
		phase, err = r.ReadPhase(context.Background())
		must(t, err)
		if phase != "predecessor_saved" {
			t.Fatal("persisted phase not read back by same runtime")
		}
		return nil
	}))
	after := f.physical(t, f.repo, "predecessor_saved")
	if after.Revision == before.Revision || f.owner.verified != 3 || f.owner.retained() != nil {
		t.Fatal("CAS did not advance the same bound journal under its owner")
	}
	view, err := f.repo.CompareAndSwap(context.Background(), before.Revision, f.record("prepared").Domain())
	if view != nil || !errors.Is(err, release.JournalConflict) {
		t.Fatal("old physical revision remained a usable CAS witness")
	}
	data, err := os.ReadFile(filepath.Join(f.path, "journal.json"))
	must(t, err)
	if !bytes.Equal(data, f.encoded(t, "predecessor_saved")) {
		t.Fatal("runtime CAS persisted unexpected physical bytes")
	}
	f.borrowed(t)
}

func TestCompositionMoveAndJournalShareOwner(t *testing.T) {
	f := newCompositionFixture(t)
	f.put(t, f.encoded(t, "prepared"))
	stage := filepath.Join(f.path, "staged.app")
	must(t, os.Mkdir(stage, 0700))
	must(t, os.WriteFile(filepath.Join(stage, "marker"), []byte("disposable tree"), 0600))
	must(t, f.with(context.Background(), func(r client.HelperRecoveryRuntime) error {
		phase, err := r.ReadPhase(context.Background())
		must(t, err)
		if phase != "prepared" {
			t.Fatal("unexpected initial phase")
		}
		before, err := r.Entries(context.Background())
		must(t, err)
		if before.App.Present || !before.Staged.Directory || !before.Staged.OwnedByEffectiveUser {
			t.Fatal("unexpected native fixed entries")
		}
		requireNativeRename(t, r.Rename(context.Background(), client.EntryStaged, client.EntryApp, before.Staged.Identity))
		after, err := r.Entries(context.Background())
		must(t, err)
		if after.Staged.Present || !after.App.Directory || after.App.Identity != before.Staged.Identity {
			t.Fatal("native move readback lost the staged identity")
		}
		// This composes two ports; application phase-transition policy is not exercised.
		return r.WritePhase(context.Background(), "new_installed")
	}))
	f.physical(t, f.repo, "new_installed")
	data, err := os.ReadFile(filepath.Join(f.config.Files.Applications.Name(), "Farol.app", "marker"))
	must(t, err)
	if string(data) != "disposable tree" || f.owner.retained() != nil {
		t.Fatal("move/journal composition changed contents or retained uncertainty")
	}
	f.borrowed(t)
}

func TestCompositionJournalBoundsAndRefusals(t *testing.T) {
	for _, kind := range []string{"8192", "8193", "invalid", "crossed", "opaque-closed", "absent"} {
		t.Run(kind, func(t *testing.T) {
			f := newCompositionFixture(t)
			data := f.encoded(t, "prepared")
			code, internal := "journal_invalid", false
			var cause error
			switch kind {
			case "8192", "8193":
				size := 8192
				if kind == "8193" {
					size++
					cause = codec.Oversized
				}
				data = append(data, bytes.Repeat([]byte(" "), size-len(data))...)
			case "invalid":
				data, cause = []byte("{invalid journal"), codec.Invalid
			case "crossed":
				crossed := f.record("prepared")
				crossed.ID = strings.Repeat("f", 32)
				var err error
				data, err = codec.EncodeJournal(crossed)
				must(t, err)
				code, cause = "journal_mismatch", codec.BindingMismatch
			case "opaque-closed":
				must(t, f.repo.Close())
				code, internal, cause = "internal", true, release.JournalClosed
			}
			if kind != "absent" {
				f.put(t, data)
			}
			before := compositionSnapshot(t, f.root)
			err := f.with(context.Background(), func(r client.HelperRecoveryRuntime) error {
				phase, err := r.ReadPhase(context.Background())
				if kind == "8192" {
					if err != nil || phase != "prepared" {
						t.Fatalf("exact physical helper limit: phase=%q err=%v", phase, err)
					}
				} else if phase != "" {
					t.Fatal("refused read returned a partial phase")
				}
				return err
			})
			if kind == "8192" {
				must(t, err)
			} else {
				classified(t, err, code, false)
				var failure *release.HelperRecoveryFailure
				if !errors.As(err, &failure) || failure.Internal != internal || cause != nil && !errors.Is(err, cause) {
					t.Fatal("real repository refusal lost classification or provenance", err)
				}
			}
			if kind == "8192" || kind == "8193" {
				view, err := f.repo.Read(context.Background())
				must(t, err)
				if view == nil || view.Value == nil || *view.Value != f.record("prepared").Domain() {
					t.Fatal("helper limit changed ordinary read semantics")
				}
			}
			if f.owner.retained() != nil || f.owner.verified != 1 {
				t.Fatal("read changed symbolic admission or retained uncertainty")
			}
			f.unchanged(t, before)
		})
	}
}

func TestCompositionAdmissionRefusalRetainsOneOwner(t *testing.T) {
	f := newCompositionFixture(t)
	f.put(t, f.encoded(t, "prepared"))
	alias := f.open(t)
	before := compositionSnapshot(t, f.root)
	err := f.with(context.Background(), func(r client.HelperRecoveryRuntime) error {
		_, err := r.ReadPhase(context.Background())
		must(t, err)
		f.owner.verify = func(context.Context) error { return errors.New("symbolic admission refused") }
		return r.WritePhase(context.Background(), "predecessor_saved")
	})
	classified(t, err, "internal", true)
	if !errors.Is(err, release.JournalUnproven) || f.owner.journalRetained != 1 || f.owner.runtimeRetained != 1 || f.owner.retained() == nil {
		t.Fatal("repository/runtime did not retain the same owner's refusal")
	}
	checks := f.owner.verified
	f.physical(t, alias, "prepared")
	must(t, f.repo.Close())
	f.config.Journal = alias
	called := false
	err = f.with(context.Background(), func(client.HelperRecoveryRuntime) error { called = true; return nil })
	classified(t, err, "recovery_attempt_unknown", true)
	if called {
		t.Fatal("another runtime entered after shared owner refusal")
	}
	f.physical(t, alias, "prepared")
	must(t, alias.Close())
	again, err := journal.New(context.Background(), f.path, operation(f.owner.request), f.owner)
	if again != nil {
		must(t, again.Close())
		t.Fatal("new repository cleared retained owner refusal")
	}
	if !errors.Is(err, release.JournalUnknown) || f.owner.verified != checks || f.owner.journalRetained != 1 || f.owner.retained() == nil {
		t.Fatal("readback, Close or another adapter rearmed admission")
	}
	f.unchanged(t, before)
}

func TestCompositionOriginalDeadlineBeforeJournalCreate(t *testing.T) {
	f := newCompositionFixture(t)
	f.put(t, f.encoded(t, "prepared"))
	before := compositionSnapshot(t, f.root)
	until := time.Now().Add(200 * time.Millisecond)
	ctx := laggingContext{Context: context.Background(), until: until}
	admitted := false
	err := f.with(ctx, func(r client.HelperRecoveryRuntime) error {
		_, err := r.ReadPhase(context.Background())
		must(t, err)
		f.owner.verify = func(c context.Context) error {
			bound, ok := c.Deadline()
			if !ok || !bound.Equal(until) {
				t.Fatal("fresh method context replaced the captured original deadline")
			}
			admitted = true
			time.Sleep(time.Until(until) + time.Millisecond)
			// Return normally so the real CAS path must check expiry before create.
			return nil
		}
		return r.WritePhase(context.Background(), "predecessor_saved")
	})
	classified(t, err, "internal", true)
	if !admitted || !errors.Is(err, context.DeadlineExceeded) || !errors.Is(err, release.JournalCancelled) || ctx.Err() != nil {
		t.Fatal("late native CAS returned success or lost its original bound", err)
	}
	if f.owner.journalRetained != 0 || f.owner.runtimeRetained != 1 || f.owner.retained() == nil {
		t.Fatal("runtime failed to retain its expired write attempt")
	}
	f.unchanged(t, before)
	f.physical(t, f.repo, "prepared")
}

func TestCompositionPostCASFenceRefusalRetainsUnknown(t *testing.T) {
	for _, kind := range []string{"runtime-refusal", "route-refusal", "opaque"} {
		t.Run(kind, func(t *testing.T) {
			f := newCompositionFixture(t)
			f.put(t, f.encoded(t, "prepared"))
			var cause error = &release.HelperRecoveryFailure{Code: "route_changed", Phase: "refused"}
			if kind == "route-refusal" {
				cause = &route.Error{Code: route.CodeChanged}
			}
			if kind == "opaque" {
				cause = errors.Join(cause, errors.New("private fence failure"))
			}
			original := f.config.Reverify
			f.config.Reverify = func(c context.Context, request release.HelperRequest) error {
				if err := original(c, request); err != nil {
					return err
				}
				// New plus CAS's two admission checks: the actual durable write
				// and its physical readback have returned before this fence.
				if f.owner.verified == 3 {
					return cause
				}
				return nil
			}
			err := f.with(context.Background(), func(r client.HelperRecoveryRuntime) error {
				_, err := r.ReadPhase(context.Background())
				must(t, err)
				return r.WritePhase(context.Background(), "verified")
			})
			var failure *release.HelperRecoveryFailure
			if !errors.As(err, &failure) || !failure.Uncertain || !errors.Is(err, cause) || f.owner.retained() == nil || f.owner.runtimeRetained != 1 {
				t.Fatal("post-CAS refusal lost persisted write uncertainty", err)
			}
			if failure.Internal != (kind == "opaque") {
				t.Fatal("original known/internal classification lost")
			}
			// Physical readback is possible but cannot clear the retained owner.
			f.physical(t, f.repo, "verified")
			called := false
			err = f.with(context.Background(), func(client.HelperRecoveryRuntime) error { called = true; return nil })
			classified(t, err, "recovery_attempt_unknown", true)
			if called || f.owner.retained() == nil {
				t.Fatal("new runtime rearmed after post-write refusal")
			}
		})
	}
}

func TestCompositionFailureAfterConfirmedEffectRetainsOwner(t *testing.T) {
	for _, kind := range []string{"move-then-fence", "journal-then-callback", "journal-then-cancel"} {
		t.Run(kind, func(t *testing.T) {
			f := newCompositionFixture(t)
			f.put(t, f.encoded(t, "prepared"))
			cause := &release.HelperRecoveryFailure{Code: "route_changed", Phase: "refused"}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if kind == "move-then-fence" {
				must(t, os.Mkdir(filepath.Join(f.path, "staged.app"), 0700))
				original := f.config.Reverify
				f.config.Reverify = func(c context.Context, request release.HelperRequest) error {
					if err := original(c, request); err != nil {
						return err
					}
					if _, err := os.Lstat(filepath.Join(f.path, "previous.app")); err == nil {
						return cause
					} else if !errors.Is(err, os.ErrNotExist) {
						return err
					}
					return nil
				}
			}
			phaseAfter := "verified"
			err := f.with(ctx, func(r client.HelperRecoveryRuntime) error {
				_, err := r.ReadPhase(context.Background())
				must(t, err)
				if kind == "move-then-fence" {
					before, err := r.Entries(context.Background())
					must(t, err)
					requireNativeRename(t, r.Rename(context.Background(), client.EntryStaged, client.EntryPrevious, before.Staged.Identity))
					// The next method refuses before CAS: its own call has no
					// unknown effect, but the scope already changed the namespace.
					phaseAfter = "prepared"
					return r.WritePhase(context.Background(), "verified")
				}
				must(t, r.WritePhase(context.Background(), "verified"))
				if kind == "journal-then-cancel" {
					cancel()
					return nil
				}
				return errors.Join(cause, errors.New("opaque application callback refusal"))
			})
			var failure *release.HelperRecoveryFailure
			if !errors.As(err, &failure) || !failure.Uncertain || f.owner.retained() == nil {
				t.Fatal("completed effect escaped scope without retained owner uncertainty", err)
			}
			if kind != "journal-then-cancel" && !errors.Is(err, cause) {
				t.Fatal("original scope failure lost")
			}
			f.physical(t, f.repo, phaseAfter)
			called := false
			err = f.with(context.Background(), func(client.HelperRecoveryRuntime) error { called = true; return nil })
			classified(t, err, "recovery_attempt_unknown", true)
			if called || f.owner.retained() == nil {
				t.Fatal("fresh adapter entered after incomplete effect scope")
			}
		})
	}
}

func TestCompositionPanicAfterEffectRetainsOwner(t *testing.T) {
	f := newCompositionFixture(t)
	f.put(t, f.encoded(t, "prepared"))
	func() {
		defer func() {
			if recover() == nil {
				t.Error("original callback panic disappeared")
			}
		}()
		_ = f.with(context.Background(), func(r client.HelperRecoveryRuntime) error {
			_, err := r.ReadPhase(context.Background())
			must(t, err)
			must(t, r.WritePhase(context.Background(), "verified"))
			panic("test-owned callback panic")
		})
	}()
	if f.owner.retained() == nil {
		t.Fatal("panicking incomplete scope lost its confirmed effect")
	}
	f.physical(t, f.repo, "verified")
	called := false
	err := f.with(context.Background(), func(client.HelperRecoveryRuntime) error { called = true; return nil })
	classified(t, err, "recovery_attempt_unknown", true)
	if called {
		t.Fatal("fresh adapter entered after an incomplete panicking scope")
	}
}

// These witnesses join application policy to tree/identity checks,
// rename/exchange and journal/rejection persistence in fresh disposable trees.
// The staged target is written directly; production staging is the desktop's
// copy. installScope uses WithAdmittedInstallation's private route seam: route, lease, slot,
// predecessor process and admission remain symbolic. Neither parsing nor these
// filesystem witnesses qualify a selected helper, process/handshake, Seatbelt,
// package, installed app, relaunch or crash recovery under real custody.
type lifecycleFixture struct {
	*compositionFixture
	rejection          *rejection.Repository
	execution          *executionapp.Service
	source, target     map[string]compositionObject
	sourceID, targetID release.HelperIdentity
}

// writeLifecycleVector installs one inert image: the original-helper identity
// documents, and, when exe is set, that executable as Contents/MacOS/Sleeper.
func writeLifecycleVector(t *testing.T, root, plist, exe string) {
	t.Helper()
	must(t, os.MkdirAll(filepath.Join(root, "Contents/Resources/app"), 0700))
	for _, document := range []struct{ from, to string }{{plist, "Contents/Info.plist"}, {"oracle.json", "Contents/Resources/app/build-identity.json"}} {
		data, err := os.ReadFile(filepath.Join("..", "identity", "testdata", document.from))
		must(t, err)
		must(t, os.WriteFile(filepath.Join(root, document.to), data, 0600))
	}
	if exe != "" {
		must(t, os.MkdirAll(filepath.Join(root, "Contents/MacOS"), 0700))
		copyFile(t, exe, filepath.Join(root, "Contents/MacOS/Sleeper"), 0700)
	}
}

func lifecycleOpen(t *testing.T, path string) *os.File {
	t.Helper()
	file, err := os.Open(path)
	must(t, err)
	t.Cleanup(func() { must(t, file.Close()) })
	return file
}

func lifecycleTree(t *testing.T, root string) map[string]compositionObject {
	t.Helper()
	out := make(map[string]compositionObject)
	for path, object := range compositionSnapshot(t, root) {
		relative, err := filepath.Rel(root, path)
		must(t, err)
		out[relative] = object
	}
	return out
}

func lifecycleRequireTree(t *testing.T, root string, expected map[string]compositionObject) {
	t.Helper()
	actual := lifecycleTree(t, root)
	if len(actual) != len(expected) {
		t.Fatal("tree inventory changed")
	}
	for path, before := range expected {
		after, ok := actual[path]
		// A namespace move may change root ctime. Every original object and
		// byte, mode and owner must survive; child metadata stays unchanged.
		if !ok || before.stat.Dev != after.stat.Dev || before.stat.Ino != after.stat.Ino ||
			before.stat.Mode != after.stat.Mode || before.stat.Uid != after.stat.Uid || before.stat.Gid != after.stat.Gid ||
			!bytes.Equal(before.data, after.data) || path != "." && !sameMetadata(before.stat, after.stat) {
			t.Fatalf("original tree bytes, identity or metadata changed at %s", path)
		}
	}
}

func newLifecycleFixture(t *testing.T) *lifecycleFixture {
	t.Helper()
	if stdruntime.GOOS != "darwin" {
		t.Skip("composition requires production Darwin rename and rejection publication")
	}
	return newLifecycleFixtureAt(t, newCompositionFixture(t))
}

func newLifecycleFixtureAt(t *testing.T, base *compositionFixture) *lifecycleFixture {
	t.Helper()
	return newLifecycleFixtureWithExecutable(t, base, "")
}

// newLifecycleFixtureWithExecutable is the same fixture whose TARGET image also
// carries one scratch executable in Contents/MacOS, so a verified apply leaves an
// installed app that a launch can pin. The target digest is the independently
// computed tree digest of that exact image. An empty exe keeps the inert vectors.
func newLifecycleFixtureWithExecutable(t *testing.T, base *compositionFixture, exe string) *lifecycleFixture {
	t.Helper()
	if stdruntime.GOOS != "darwin" {
		t.Skip("composition requires production Darwin rename and rejection publication")
	}
	f := &lifecycleFixture{compositionFixture: base}
	// Independent original-helper vectors differ in plist bytes/digest while
	// keeping the same parsed version/build. They are inert, unsigned images.
	build := func(digest string) release.HelperBuild {
		return release.HelperBuild{Digest: digest, Version: "1.2.3-preview.4", BuildID: strings.Repeat("a", 64)}
	}
	request := f.config.Request
	request.Schema, request.Action, request.Home = "farol.installed-update/1", "apply", f.root
	request.Source = build("6fffca33b1a4831aecd152a758c4b819e7cc60a844afda73b906b874a8d3f6f3")
	targetDigest := "5655e32d0fd60f4acc2347182e9a779ab89266ecd8f970d78132233996e6e60f"
	if exe != "" {
		probe := filepath.Join(t.TempDir(), "probe.app")
		writeLifecycleVector(t, probe, "oracle.bplist", exe)
		targetDigest = treeDigest(t, probe)
	}
	request.Target = build(targetDigest)
	request.Drain = release.HelperDrain{Status: "reconciled", AcceptedSource: request.Source.BuildID, AcceptedTarget: request.Target.BuildID}
	request.PID, request.ProcessStart, request.WaitSeconds = 123, "symbolic-process-start", 30
	must(t, f.repo.Close())
	f.owner.request, f.config.Request = request, request
	f.repo = f.open(t)
	f.config.Journal = f.repo
	var err error
	f.rejection, err = rejection.New(context.Background(), f.config.Files.Operation, f.owner.directory, operation(request), f.owner, f.config.Until)
	must(t, err)
	t.Cleanup(func() { must(t, f.rejection.Close()) })
	f.config.Rejection = f.rejection

	app := filepath.Join(f.config.Files.Applications.Name(), "Farol.app")
	stage := filepath.Join(f.path, "staged.app")
	writeLifecycleVector(t, app, "oracle.xml", "")
	must(t, os.Mkdir(stage, 0700))
	writeLifecycleVector(t, stage, "oracle.bplist", exe)
	stageFile := lifecycleOpen(t, stage)
	stageID := compositionIdentity(t, stageFile)
	stageVerifier, err := tree.New(f.config.Files.Operation, stageFile, "staged.app", tree.Expected{TreeSHA256: request.Target.Digest, Version: request.Target.Version, BuildID: request.Target.BuildID}, identity.Verify)
	must(t, err)
	_, err = stageVerifier.Verify(context.Background())
	must(t, err)
	f.source, f.target = lifecycleTree(t, app), lifecycleTree(t, stage)
	f.sourceID = snapshot(entryState{present: true, stat: f.source["."].stat}).Identity
	f.targetID = release.HelperIdentity{Device: stageID.Device, Inode: stageID.Inode}
	if f.sourceID == f.targetID || f.sourceID.Device != f.targetID.Device {
		t.Fatal("fixture must supply distinct same-device exchange objects")
	}
	return f
}

// Each completed scope is followed by a fresh action request for the same
// operation. Updating this symbolic owner supplies no real lease/admission.
func (f *lifecycleFixture) input(t *testing.T, action string) []byte {
	t.Helper()
	f.config.Request.Action, f.owner.request.Action = action, action
	return requestWire(t, f.config.Request)
}

// requestWire is the request as the desktop writes it, checked to parse back.
func requestWire(t *testing.T, r release.HelperRequest) []byte {
	t.Helper()
	build := func(b release.HelperBuild) map[string]any {
		return map[string]any{"digest": b.Digest, "version": b.Version, "buildId": b.BuildID}
	}
	wire, err := json.Marshal(map[string]any{
		"schema": r.Schema, "action": r.Action, "home": r.Home, "operationId": r.OperationID,
		"source": build(r.Source), "target": build(r.Target),
		"drain": map[string]any{"status": r.Drain.Status, "acceptedSource": r.Drain.AcceptedSource, "acceptedTarget": r.Drain.AcceptedTarget},
		"pid":   r.PID, "processStart": r.ProcessStart, "waitSeconds": r.WaitSeconds, "relaunch": r.Relaunch,
	})
	must(t, err)
	parsed, err := inputapp.NewRequests(inputnative.JSONDecoder{}).Parse(context.Background(), wire)
	must(t, err)
	if !reflect.DeepEqual(parsed, r) {
		t.Fatal("wire request crossed captured native operation")
	}
	return wire
}

func (f *lifecycleFixture) apply(t *testing.T) (result *executionapp.ApplyResult, err error) {
	t.Helper()
	wire := f.input(t, "apply")
	err = installScope(f.compositionFixture, context.Background(), func(native client.HelperInstallationRuntime) error {
		f.execution, err = executionapp.Bind(context.Background(), wire, inputapp.NewRequests(inputnative.JSONDecoder{}), native)
		if err != nil {
			return err
		}
		result, err = f.execution.Apply(context.Background(), executionapp.ApplyCommand{})
		return err
	})
	return
}

func (f *lifecycleFixture) recover(t *testing.T) (phase string, err error) {
	t.Helper()
	wire := f.input(t, "recover")
	err = installScope(f.compositionFixture, context.Background(), func(native client.HelperInstallationRuntime) error {
		s, err := recovery.Bind(context.Background(), wire, inputapp.NewRequests(inputnative.JSONDecoder{}), native)
		if err != nil {
			return err
		}
		if _, err := s.Inspect(context.Background(), recovery.InspectQuery{}); err != nil {
			return err
		}
		result, err := s.Reconcile(context.Background(), recovery.ReconcileCommand{})
		if err != nil {
			return err
		}
		phase = result.Phase
		return nil
	})
	return
}

func TestLifecycleCompositionApplyRecoverRollback(t *testing.T) {
	for _, start := range []string{"apply", "observed-exchange"} {
		t.Run(start, func(t *testing.T) {
			f := newLifecycleFixture(t)
			before := compositionSnapshot(t, f.root)
			entered := false
			err := WithAdmittedInstallation(context.Background(), f.config, func(AdmittedInstallation) error { entered = true; return nil })
			if err == nil || entered {
				t.Fatal("raw test descriptors supplied real route custody")
			}
			f.unchanged(t, before)
			if start == "apply" {
				result, err := f.apply(t)
				must(t, err)
				if result == nil || result.Result != (executionapp.Result{Phase: "verified"}) {
					t.Fatal("apply did not settle verified", result)
				}
			} else {
				// Construct a physically witnessed intermediate state. This is
				// not an actual helper crash, lost ACK or permission to replay.
				must(t, installScope(f.compositionFixture, context.Background(), func(native client.HelperInstallationRuntime) error {
					if err := native.Prepare(context.Background()); err != nil {
						return err
					}
					return native.Exchange(context.Background(), client.EntryApp, client.EntryStaged, f.sourceID, f.targetID)
				}))
				f.physical(t, f.repo, "prepared")
				lifecycleRequireTree(t, filepath.Join(f.path, "staged.app"), f.source)
			}
			if start == "apply" {
				f.physical(t, f.repo, "verified")
			}
			before = compositionSnapshot(t, f.root)
			phase, err := f.recover(t)
			must(t, err)
			if phase != "verified" {
				t.Fatal("recovery did not observe/finish target pair", phase)
			}
			if start == "apply" {
				f.unchanged(t, before)
			}
			f.physical(t, f.repo, "verified")
			lifecycleRequireTree(t, filepath.Join(f.config.Files.Applications.Name(), "Farol.app"), f.target)
			lifecycleRequireTree(t, filepath.Join(f.path, "previous.app"), f.source)
			wire := f.input(t, "rollback")
			must(t, installScope(f.compositionFixture, context.Background(), func(native client.HelperInstallationRuntime) error {
				s, err := executionapp.Bind(context.Background(), wire, inputapp.NewRequests(inputnative.JSONDecoder{}), native)
				if err != nil {
					return err
				}
				result, err := s.Rollback(context.Background(), executionapp.RollbackCommand{})
				if err == nil && (result == nil || result.Result != (executionapp.Result{Phase: "rolled_back"})) {
					t.Fatal("rollback did not settle original source", result)
				}
				return err
			}))
			f.physical(t, f.repo, "rolled_back")
			lifecycleRequireTree(t, filepath.Join(f.config.Files.Applications.Name(), "Farol.app"), f.source)
			lifecycleRequireTree(t, filepath.Join(f.path, "failed.app"), f.target)
			for _, name := range []string{"staged.app", "previous.app", "rejected-target.json"} {
				_, err := os.Lstat(filepath.Join(f.path, name))
				if !errors.Is(err, os.ErrNotExist) {
					t.Fatal("explicit rollback left unexpected entry", name, err)
				}
			}
			before = compositionSnapshot(t, f.root)
			phase, err = f.recover(t)
			must(t, err)
			if phase != "rolled_back" || f.owner.retained() != nil {
				t.Fatal("terminal recovery changed rollback disposition", phase)
			}
			f.unchanged(t, before)
		})
	}
}

// Alter only a disposable target document after the confirmed new_installed CAS.
// Actual MatchesTree must detect the changed digest and drive app compensation.
func (f *lifecycleFixture) corruptInstalledTarget(t *testing.T) *bool {
	t.Helper()
	changed := false
	original := f.config.Reverify
	f.config.Reverify = func(ctx context.Context, request release.HelperRequest) error {
		if err := original(ctx, request); err != nil {
			return err
		}
		if !changed && f.diskPhase(t) == "new_installed" {
			must(t, os.WriteFile(filepath.Join(f.config.Files.Applications.Name(), "Farol.app/Contents/Info.plist"), []byte("disposable target corruption"), 0600))
			changed = true
		}
		return nil
	}
	return &changed
}

func (f *lifecycleFixture) diskPhase(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(f.path, "journal.json"))
	if errors.Is(err, os.ErrNotExist) {
		return ""
	}
	must(t, err)
	value, err := codec.DecodeJournal(data, f.record("prepared").Operation)
	must(t, err)
	return value.Phase
}

func (f *lifecycleFixture) rejected(t *testing.T) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(f.path, "rejected-target.json"))
	must(t, err)
	value, err := codec.DecodeRejectedTarget(data, f.record("rolled_back").Operation)
	must(t, err)
	if value.Device != f.targetID.Device || value.Inode != f.targetID.Inode {
		t.Fatal("rejected record lost original target inode")
	}
	lifecycleRequireTree(t, filepath.Join(f.config.Files.Applications.Name(), "Farol.app"), f.source)
	failed := lifecycleTree(t, filepath.Join(f.path, "failed.app"))
	if snapshot(entryState{present: true, stat: failed["."].stat}).Identity != f.targetID ||
		!bytes.Equal(failed["Contents/Info.plist"].data, []byte("disposable target corruption")) {
		t.Fatal("failed tree did not retain the actual changed target")
	}
}

func TestLifecycleCompositionApplyCompensatesRejectedTree(t *testing.T) {
	f := newLifecycleFixture(t)
	changed := f.corruptInstalledTarget(t)
	result, err := f.apply(t)
	must(t, err)
	if !*changed || result == nil || result.Result != (executionapp.Result{Phase: "rolled_back", Code: "target_verification"}) {
		t.Fatal("real negative tree observation did not complete compensation", result)
	}
	f.physical(t, f.repo, "rolled_back")
	f.rejected(t)
	before := compositionSnapshot(t, f.root)
	phase, err := f.recover(t)
	must(t, err)
	if phase != "rolled_back" || f.owner.retained() != nil {
		t.Fatal("rejected target recovery changed terminal outcome", phase)
	}
	f.unchanged(t, before)
}

func TestLifecycleCompositionFailureRetainsOwner(t *testing.T) {
	for _, point := range []string{"prepared-ack", "post-exchange-fence", "journal-admission", "journal-ack", "rejection-admission", "rejection-ack"} {
		t.Run(point, func(t *testing.T) {
			f := newLifecycleFixture(t)
			if strings.HasPrefix(point, "rejection-") {
				f.corruptInstalledTarget(t)
			}
			cause := &release.HelperRecoveryFailure{Code: "slot_changed", Phase: "refused"}
			injected := false
			present := func(name string) bool {
				_, err := os.Lstat(filepath.Join(f.path, name))
				if errors.Is(err, os.ErrNotExist) {
					return false
				}
				must(t, err)
				return true
			}
			if point == "journal-admission" || point == "rejection-admission" {
				// This is the real repository's borrowed admission callback,
				// not a fake CAS or Record result and not a syscall injection.
				f.owner.verify = func(context.Context) error {
					if point == "journal-admission" && present("previous.app") && f.diskPhase(t) == "prepared" ||
						point == "rejection-admission" && present("failed.app") {
						injected = true
						return cause
					}
					return nil
				}
			} else {
				original := f.config.Reverify
				f.config.Reverify = func(ctx context.Context, request release.HelperRequest) error {
					if err := original(ctx, request); err != nil {
						return err
					}
					app := filepath.Join(f.config.Files.Applications.Name(), "Farol.app")
					var appID release.HelperIdentity
					if point == "post-exchange-fence" {
						// Native Exchange has returned successfully; fail the
						// following tree-verification fence, not the syscall.
						info, err := os.Open(app)
						must(t, err)
						id := compositionIdentity(t, info)
						appID = release.HelperIdentity{Device: id.Device, Inode: id.Inode}
						must(t, info.Close())
					}
					if point == "prepared-ack" && f.diskPhase(t) == "prepared" ||
						point == "post-exchange-fence" && appID == f.targetID ||
						point == "journal-ack" && f.diskPhase(t) == "new_installed" ||
						point == "rejection-ack" && present("rejected-target.json") {
						injected = true
						return cause
					}
					return nil
				}
			}
			result, err := f.apply(t)
			var failure *executionapp.Failure
			if !injected || result != nil || !errors.As(err, &failure) || !failure.Uncertain || f.owner.retained() == nil {
				t.Fatal("incomplete native effect scope returned success or lost uncertainty", result, err)
			}
			if point == "journal-admission" {
				if !errors.Is(err, release.JournalUnproven) || f.owner.journalRetained != 1 {
					t.Fatal("actual journal admission refusal lost", err)
				}
			} else if !errors.Is(err, cause) {
				t.Fatal("original fence/rejection cause lost", err)
			}
			phase := map[string]string{
				"prepared-ack": "prepared", "post-exchange-fence": "prepared",
				"journal-admission": "prepared", "journal-ack": "new_installed",
				"rejection-admission": "rollback_started", "rejection-ack": "rollback_started",
			}[point]
			view := f.physical(t, f.repo, phase)
			app := filepath.Join(f.config.Files.Applications.Name(), "Farol.app")
			switch point {
			case "prepared-ack":
				lifecycleRequireTree(t, app, f.source)
				lifecycleRequireTree(t, filepath.Join(f.path, "staged.app"), f.target)
			case "post-exchange-fence":
				lifecycleRequireTree(t, app, f.target)
				lifecycleRequireTree(t, filepath.Join(f.path, "staged.app"), f.source)
			case "journal-admission", "journal-ack":
				lifecycleRequireTree(t, app, f.target)
				lifecycleRequireTree(t, filepath.Join(f.path, "previous.app"), f.source)
			case "rejection-admission":
				lifecycleRequireTree(t, app, f.source)
				if present("rejected-target.json") {
					t.Fatal("refused rejection was published")
				}
			case "rejection-ack":
				f.rejected(t)
			}
			before, checks := compositionSnapshot(t, f.root), f.owner.verified
			copyService := *f.execution
			repeated, retryErr := copyService.Apply(context.Background(), executionapp.ApplyCommand{})
			var consumed *executionapp.Failure
			if repeated != nil || !errors.As(retryErr, &consumed) || consumed.Code != "execution_attempt_unknown" || !consumed.Uncertain {
				t.Fatal("application copy permitted a second apply", retryErr)
			}
			_, err = f.recover(t)
			classified(t, err, "recovery_attempt_unknown", true)
			if strings.HasPrefix(point, "rejection-") {
				err = f.rejection.Record(context.Background(), f.targetID)
				classified(t, err, "attempt_used", true)
			}
			_, err = f.repo.CompareAndSwap(context.Background(), view.Revision, *view.Value)
			if !errors.Is(err, release.JournalUnknown) {
				t.Fatal("physical readback rearmed journal", err)
			}
			alias, err := journal.New(context.Background(), f.path, operation(f.config.Request), f.owner)
			if alias != nil {
				must(t, alias.Close())
				t.Fatal("fresh repository cleared unknown owner")
			}
			if !errors.Is(err, release.JournalUnknown) || f.owner.verified != checks || f.owner.retained() == nil {
				t.Fatal("fresh scope/repository reentered original admission", err)
			}
			f.unchanged(t, before)
		})
	}
}

// These witnesses run the application Milestone (Inspect, then Execute) over the
// real installation runtime through WithAdmittedInstallation's route seam, with
// real journal and rejection repositories on disposable trees. As in the
// lifecycle witnesses, route, lease, slot, predecessor process and admission
// stay symbolic: they establish composition of the existing owners, not custody,
// a selected helper, relaunch or installed use. The relaunch port is always nil.

func milestoneRoutes(ctx context.Context) error { return ctx.Err() }

// closed marks the request as a confirmed-closed predecessor request, which
// binds rollback to the exact pre-ACK journal revision and entry pair.
func (f *lifecycleFixture) milestoneRequest(action string, closed bool) release.HelperRequest {
	request := f.config.Request
	request.Action = action
	if closed {
		location := "legacy"
		request.InstallLocation = &location
		request.Predecessor = &release.HelperPredecessor{
			Kind: "confirmed_closed", StartedAt: "2026-10-16T12:00:00Z", LastQuitSHA256: strings.Repeat("6", 64),
			StateIdentity: release.HelperIdentity{Device: "11", Inode: "12"},
		}
		request.LeaseIdentity = &release.HelperIdentity{Device: "11", Inode: "13"}
	}
	f.config.Request, f.owner.request = request, request
	return request
}

// inspect observes through the sealed read-only projection, in its own scope.
func (f *lifecycleFixture) inspect(t *testing.T, m *executionapp.Milestone) (*executionapp.Readiness, error) {
	t.Helper()
	var ready *executionapp.Readiness
	err := withObservation(context.Background(), ObservationConfig{
		Request: f.config.Request, Files: f.config.Files, Journal: f.repo, Until: f.config.Until,
		Reverify: f.config.Reverify, Unknown: f.config.Unknown, RetainUnknown: f.config.RetainUnknown,
	}, milestoneRoutes, func(observation client.HelperInstallationObservation) error {
		var e error
		ready, e = m.Inspect(context.Background(), observation)
		return e
	})
	return ready, err
}

// execute runs Milestone.Execute in a separate admitted scope. The callback
// receives the value as the application's AdmittedRuntime without any assertion.
func (f *lifecycleFixture) execute(t *testing.T, m *executionapp.Milestone, ready *executionapp.Readiness) (*executionapp.Result, error) {
	t.Helper()
	var result *executionapp.Result
	err := withAdmittedInstallation(context.Background(), f.config, milestoneRoutes, func(native AdmittedInstallation) error {
		var runtime executionapp.AdmittedRuntime = native
		var e error
		result, e = m.Execute(context.Background(), runtime, ready, nil)
		return e
	})
	return result, err
}

func (f *lifecycleFixture) milestone(t *testing.T, action string, closed bool) (*executionapp.Milestone, *executionapp.Readiness) {
	t.Helper()
	m, err := executionapp.NewMilestone(context.Background(), f.milestoneRequest(action, closed))
	must(t, err)
	ready, err := f.inspect(t, m)
	must(t, err)
	if ready == nil {
		t.Fatal("inspection produced no readiness")
	}
	return m, ready
}

func TestMilestoneCompositionApplyThenClosedRollback(t *testing.T) {
	f := newLifecycleFixture(t)
	before := compositionSnapshot(t, f.root)
	m, ready := f.milestone(t, "apply", true)
	// Inspection is observation only: no journal, no entry, no retention.
	f.unchanged(t, before)
	if f.owner.retained() != nil {
		t.Fatal("inspection retained uncertainty")
	}
	result, err := f.execute(t, m, ready)
	must(t, err)
	if result == nil || *result != (executionapp.Result{Phase: "verified"}) {
		t.Fatal("apply did not settle verified", result)
	}
	f.physical(t, f.repo, "verified")
	lifecycleRequireTree(t, filepath.Join(f.config.Files.Applications.Name(), "Farol.app"), f.target)
	lifecycleRequireTree(t, filepath.Join(f.path, "previous.app"), f.source)

	// One Milestone is one attempt, including through a copy and a fresh scope.
	repeated, err := f.execute(t, m, ready)
	var consumed *executionapp.Failure
	if repeated != nil || !errors.As(err, &consumed) || consumed.Code != "execution_attempt_unknown" || !consumed.Uncertain {
		t.Fatal("a Milestone executed twice", repeated, err)
	}

	// Closed rollback binds to its own fresh pre-ACK observation.
	m, ready = f.milestone(t, "rollback", true)
	result, err = f.execute(t, m, ready)
	must(t, err)
	if result == nil || *result != (executionapp.Result{Phase: "rolled_back"}) {
		t.Fatal("closed rollback did not settle rolled_back", result)
	}
	f.physical(t, f.repo, "rolled_back")
	lifecycleRequireTree(t, filepath.Join(f.config.Files.Applications.Name(), "Farol.app"), f.source)
	lifecycleRequireTree(t, filepath.Join(f.path, "failed.app"), f.target)
}

func TestMilestoneCompositionTargetVerificationCompensates(t *testing.T) {
	f := newLifecycleFixture(t)
	changed := f.corruptInstalledTarget(t)
	m, ready := f.milestone(t, "apply", true)
	result, err := f.execute(t, m, ready)
	must(t, err)
	if !*changed || result == nil || *result != (executionapp.Result{Phase: "rolled_back", Code: "target_verification"}) {
		t.Fatal("negative tree observation did not compensate", result)
	}
	f.physical(t, f.repo, "rolled_back")
	f.rejected(t)
}

// Execute without matching readiness refuses before any effect, and a stale
// readiness (the world changed after inspection) is refused by Recheck.
func TestMilestoneCompositionRefusesWithoutFreshReadiness(t *testing.T) {
	t.Run("missing", func(t *testing.T) {
		f := newLifecycleFixture(t)
		m, _ := f.milestone(t, "apply", true)
		before := compositionSnapshot(t, f.root)
		result, err := f.execute(t, m, nil)
		var failure *executionapp.Failure
		if result != nil || !errors.As(err, &failure) || failure.Code != "readiness_required" {
			t.Fatal("execution accepted missing readiness", result, err)
		}
		f.unchanged(t, before)
	})
	t.Run("stale", func(t *testing.T) {
		f := newLifecycleFixture(t)
		m, ready := f.milestone(t, "apply", true)
		// A journal appears after inspection: operation_exists on Recheck.
		scope := f.execute
		must(t, installScope(f.compositionFixture, context.Background(), func(native client.HelperInstallationRuntime) error { return native.Prepare(context.Background()) }))
		result, err := scope(t, m, ready)
		var failure *executionapp.Failure
		if result != nil || !errors.As(err, &failure) || failure.Code != "operation_exists" {
			t.Fatal("stale readiness reached an effect", result, err)
		}
		f.physical(t, f.repo, "prepared")
	})
}

// The exported entry uses the live route borrow, which raw test
// descriptors cannot satisfy; it also refuses a nil callback or rejection owner.
func TestWithAdmittedInstallationRefusesWithoutRealRoutesOrOwners(t *testing.T) {
	f := newLifecycleFixture(t)
	entered := false
	if err := WithAdmittedInstallation(context.Background(), f.config, func(AdmittedInstallation) error { entered = true; return nil }); err == nil || entered {
		t.Fatal("raw test descriptors supplied real route custody")
	}
	if err := WithAdmittedInstallation(context.Background(), f.config, nil); err == nil {
		t.Fatal("nil callback accepted")
	}
	config := f.config
	config.Rejection = nil
	if err := withAdmittedInstallation(context.Background(), config, milestoneRoutes, func(AdmittedInstallation) error { entered = true; return nil }); err == nil || entered {
		t.Fatal("missing rejection owner accepted")
	}
}

// A staged tree whose content changes after inspection, with the same directory
// identity, is refused by the Recheck inside Execute. The returned error is the
// application's direct Failure, built exactly as operation.call builds it: the
// native refusal joined into Cause, with Internal and Uncertain both false. It
// is a clean pre-effect refusal (boot maps it to exit 70), not an unknown.
func TestMilestoneCompositionChangedStagedContentIsACleanRefusal(t *testing.T) {
	f := newLifecycleFixture(t)
	m, ready := f.milestone(t, "apply", true)
	stage := filepath.Join(f.path, "staged.app")
	identity := func() release.HelperIdentity {
		info, err := os.Open(stage)
		must(t, err)
		defer info.Close()
		id := compositionIdentity(t, info)
		return release.HelperIdentity{Device: id.Device, Inode: id.Inode}
	}
	before := identity()
	must(t, os.WriteFile(filepath.Join(stage, "Contents/Info.plist"), []byte("content changed after inspection"), 0600))
	if identity() != before {
		t.Fatal("setup changed the staged directory identity")
	}
	snapshot := compositionSnapshot(t, f.root)
	result, err := f.execute(t, m, ready)
	failure, direct := err.(*executionapp.Failure)
	if result != nil || !direct || failure == nil {
		t.Fatal("execution did not return a direct application Failure", result, err)
	}
	t.Logf("real refusal: code=%q phase=%q internal=%v uncertain=%v", failure.Code, failure.Phase, failure.Internal, failure.Uncertain)
	if failure.Internal || failure.Uncertain || failure.Phase != "refused" || failure.Code == "" {
		t.Fatal("clean native refusal was classified unknown", failure)
	}
	var native *release.HelperRecoveryFailure
	if !errors.As(failure, &native) || native.Code != failure.Code {
		t.Fatal("the native refusal is not retained as the joined cause", failure.Cause)
	}
	// No effect: no journal, app and staged trees as they were, nothing retained.
	f.unchanged(t, snapshot)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	view, readErr := f.repo.ReadHelper(ctx)
	must(t, readErr)
	if _, statErr := os.Lstat(filepath.Join(f.path, "journal.json")); !errors.Is(statErr, os.ErrNotExist) || view.Value != nil || f.owner.retained() != nil {
		t.Fatal("a refused execution wrote a journal or retained uncertainty")
	}
}

// These witnesses run a live recover WITH relaunch end to end over the real
// installation runtime, the real journal and the ORIGINAL recovery owner, in the
// owner's slot (legacy) mode, with the same symbolic OS launch seam as
// milestonerelaunch_test.go. Intermediate journal states are constructed through
// the runtime's own Prepare/Exchange/WritePhase; none is an actual helper crash.
// Only a recovery that settled verified launches: cancelled and rolled_back
// never measure, build or open (Python update_helper.py:1388).

// recoverPolicies is the adapter of the original recovery owner, as
// recovery.Policies composes it for the updater.
type recoverPolicies struct{}

func (recoverPolicies) Observe(ctx context.Context, r release.HelperRequest, o client.HelperRecoveryObservation) (capability.HelperRecoveryInspection, error) {
	return recovery.Policies{}.Observe(ctx, r, o)
}
func (recoverPolicies) Bind(ctx context.Context, r release.HelperRequest, n client.HelperRecoveryRuntime) (capability.HelperRecoveryReconciliation, error) {
	return recovery.Policies{}.Bind(ctx, r, n)
}

// stage constructs a journal/tree state through the runtime's own effects.
func (f *relaunchLifecycle) stage(t *testing.T, fn func(client.HelperInstallationRuntime) error) {
	t.Helper()
	must(t, installScope(f.compositionFixture, context.Background(), fn))
}

func (f *relaunchLifecycle) recoverMilestone(t *testing.T, policies ...capability.HelperRecoveryPolicies) (*executionapp.Milestone, *executionapp.Readiness, error) {
	t.Helper()
	m, err := executionapp.NewMilestone(context.Background(), f.relaunchRequest("recover", true), policies...)
	must(t, err)
	ready, err := f.inspect(t, m)
	return m, ready, err
}

func (f *relaunchLifecycle) requireNoLaunch(t *testing.T) {
	t.Helper()
	if f.measures != 0 || f.builds != 0 || f.fake.opens != 0 {
		t.Fatal("a recovery that did not settle verified launched", f.measures, f.builds, f.fake.opens)
	}
}

// A prepared journal whose exchange already happened (app=target, staged=source)
// reconciles to verified; the launch then runs exactly as after a verified apply,
// with the hint naming the recover action and phase "completed".
func TestMilestoneRecoverRelaunchCompletesAfterReconcilingToVerified(t *testing.T) {
	f := newFakeRelaunchLifecycle(t)
	f.stage(t, func(native client.HelperInstallationRuntime) error {
		if err := native.Prepare(context.Background()); err != nil {
			return err
		}
		return native.Exchange(context.Background(), client.EntryApp, client.EntryStaged, f.sourceID, f.targetID)
	})
	f.physical(t, f.repo, "prepared")
	m, ready, err := f.recoverMilestone(t, recoverPolicies{})
	must(t, err)
	result, err := f.run(t, m, ready)
	if err != nil {
		t.Fatal(describe(err))
	}
	if result == nil || *result != (executionapp.Result{Phase: "completed"}) {
		t.Fatal("a recovery that reconciled to verified did not complete", result)
	}
	f.physical(t, f.repo, "completed")
	if want := []string{"prepared", "verified", "launch_requested", "completed"}; !containsInOrder(f.phases, want[1:]) {
		t.Fatalf("journal order %v does not contain %v", f.phases, want[1:])
	}
	if f.measures != 1 || f.builds != 1 || f.fake.opens != 1 {
		t.Fatal("measure, arguments and open must each run once", f.measures, f.builds, f.fake.opens)
	}
	for step, phases := range map[string][]string{"measure": f.atMeasure, "arguments": f.atBuild, "open": f.fake.phases} {
		if len(phases) != 1 || phases[0] != "launch_requested" {
			t.Fatalf("%s did not run at launch_requested: %v", step, phases)
		}
	}
	arguments := f.fake.arguments[0]
	if len(arguments) != 6 || arguments[0] != "/usr/bin/open" || arguments[1] != "-n" || arguments[3] != f.app {
		t.Fatalf("argv %q (image %s)", arguments, f.app)
	}
	hint := relaunchHintOf(t, arguments[5])
	if hint.OperationID != f.config.Request.OperationID || hint.Action != "recover" || hint.Phase != "completed" ||
		hint.BuildID != f.config.Request.Target.BuildID || hint.Helper.ProcessStart != relaunchSelfStart {
		t.Fatalf("hint %+v", hint)
	}
	lifecycleRequireTree(t, f.app, f.target)
	lifecycleRequireTree(t, filepath.Join(f.path, "previous.app"), f.source)
	if f.owner.retained() != nil {
		t.Fatal("a completed recovery retained uncertainty", f.owner.retained())
	}
}

// A journal that already settled verified (the apply wrote it, then the helper
// stopped before the launch) is recovered by launching: reconcile observes the
// pair and keeps the phase, and verified is the launch condition.
func TestMilestoneRecoverRelaunchLaunchesAnAlreadyVerifiedJournal(t *testing.T) {
	f := newFakeRelaunchLifecycle(t)
	m, ready := f.prepare(t, "apply", false)
	result, err := f.run(t, m, ready)
	must(t, err)
	if result == nil || *result != (executionapp.Result{Phase: "verified"}) {
		t.Fatal("setup apply", result)
	}
	m, ready, err = f.recoverMilestone(t, recoverPolicies{})
	must(t, err)
	result, err = f.run(t, m, ready)
	if err != nil {
		t.Fatal(describe(err))
	}
	if result == nil || *result != (executionapp.Result{Phase: "completed"}) {
		t.Fatal("a verified journal was not launched to completion", result)
	}
	f.physical(t, f.repo, "completed")
	if f.measures != 1 || f.builds != 1 || f.fake.opens != 1 {
		t.Fatal("exactly one launch expected", f.measures, f.builds, f.fake.opens)
	}
}

// A prepared journal whose exchange never happened (app=source, staged=target) is
// cancelled by the recovery. Cancelled is not verified: nothing is launched.
func TestMilestoneRecoverRelaunchCancelledNeverLaunches(t *testing.T) {
	f := newFakeRelaunchLifecycle(t)
	f.stage(t, func(native client.HelperInstallationRuntime) error { return native.Prepare(context.Background()) })
	f.physical(t, f.repo, "prepared")
	m, ready, err := f.recoverMilestone(t, recoverPolicies{})
	must(t, err)
	result, err := f.run(t, m, ready)
	if err != nil {
		t.Fatal(describe(err))
	}
	if result == nil || *result != (executionapp.Result{Phase: "cancelled"}) {
		t.Fatal("the unexchanged pair was not cancelled", result)
	}
	f.physical(t, f.repo, "cancelled")
	f.requireNoLaunch(t)
	lifecycleRequireTree(t, f.app, f.source)
	lifecycleRequireTree(t, filepath.Join(f.path, "staged.app"), f.target)
	if f.owner.retained() != nil {
		t.Fatal("a cancelled recovery retained uncertainty", f.owner.retained())
	}
}

// A rollback that stopped at rollback_started is repaired to rolled_back (the
// exchange is finished and the target is kept as failed.app). Rolled back is not
// verified: nothing is launched.
func TestMilestoneRecoverRelaunchRollbackRepairLaunchesSource(t *testing.T) {
	f := newFakeRelaunchLifecycle(t)
	m, ready := f.prepare(t, "apply", false)
	result, err := f.run(t, m, ready)
	must(t, err)
	if result == nil || *result != (executionapp.Result{Phase: "verified"}) {
		t.Fatal("setup apply", result)
	}
	must(t, withAdmittedInstallation(context.Background(), f.config, milestoneRoutes, func(native AdmittedInstallation) error {
		// The runtime writes only against a revision it has read in this scope.
		if _, err := native.ReadPhase(context.Background()); err != nil {
			return err
		}
		return native.WritePhase(context.Background(), "rollback_started")
	}))
	f.physical(t, f.repo, "rollback_started")
	m, ready, err = f.recoverMilestone(t, recoverPolicies{})
	must(t, err)
	result, err = f.run(t, m, ready)
	if err != nil {
		t.Fatal(describe(err))
	}
	if result == nil || *result != (executionapp.Result{Phase: "rollback_completed"}) {
		t.Fatal("the interrupted rollback was not repaired", result)
	}
	f.physical(t, f.repo, "rollback_completed")
	if f.fake.opens != 1 || f.fake.arguments[0][1] != "-n" || f.fake.arguments[0][3] != f.app {
		t.Fatal("restored source not relaunched", f.fake.arguments)
	}
	lifecycleRequireTree(t, f.app, f.source)
	lifecycleRequireTree(t, filepath.Join(f.path, "failed.app"), f.target)
}

// A recovery that settled verified but whose clean launch failed reports the
// original launch_failed; the journal keeps launch_requested.
func TestMilestoneRecoverRelaunchCleanLaunchFailure(t *testing.T) {
	f := newFakeRelaunchLifecycle(t)
	f.fake.err = fail("launch_failed", false, false, nil)
	f.stage(t, func(native client.HelperInstallationRuntime) error {
		if err := native.Prepare(context.Background()); err != nil {
			return err
		}
		return native.Exchange(context.Background(), client.EntryApp, client.EntryStaged, f.sourceID, f.targetID)
	})
	m, ready, err := f.recoverMilestone(t, recoverPolicies{})
	must(t, err)
	result, err := f.run(t, m, ready)
	if err != nil {
		t.Fatal(describe(err))
	}
	if result == nil || *result != (executionapp.Result{Phase: "launch_requested", Code: "launch_failed"}) {
		t.Fatal("clean launch failure was not reported", result)
	}
	f.physical(t, f.repo, "launch_requested")
	if f.fake.opens != 1 || f.owner.retained() != nil {
		t.Fatal("clean failure retried or retained uncertainty", f.fake.opens, f.owner.retained())
	}
}

// The recovery owner's own single attempt: a second Reconcile through the same
// bound service is the unknown, uncertain recovery_attempt_unknown and changes
// nothing.
func TestMilestoneRecoverSecondReconcileIsAttemptUnknown(t *testing.T) {
	f := newFakeRelaunchLifecycle(t)
	f.stage(t, func(native client.HelperInstallationRuntime) error { return native.Prepare(context.Background()) })
	request := f.relaunchRequest("recover", true)
	err := withAdmittedInstallation(context.Background(), f.config, milestoneRoutes, func(native AdmittedInstallation) error {
		service, err := recoverPolicies{}.Bind(context.Background(), request, native)
		if err != nil {
			return err
		}
		phase, err := service.Reconcile(context.Background())
		if err != nil || phase != "cancelled" {
			t.Fatal("first reconcile", phase, describe(err))
		}
		again, err := service.Reconcile(context.Background())
		var failure *recovery.Failure
		if again != "" || !errors.As(err, &failure) || failure.Code != "recovery_attempt_unknown" || !failure.Uncertain {
			t.Fatal("a second reconcile was not an unknown attempt", again, err)
		}
		return nil
	})
	must(t, err)
	f.physical(t, f.repo, "cancelled")
}

// The pre-ACK Inspect is the original read-only pair check: a prepared journal
// whose entries match no recognised pair is a clean recovery_pair refusal at
// readiness, before anything could be told to quit and with nothing changed.
func TestMilestoneRecoverRelaunchUnrecognisedPairRefusesAtReadiness(t *testing.T) {
	f := newFakeRelaunchLifecycle(t)
	f.stage(t, func(native client.HelperInstallationRuntime) error { return native.Prepare(context.Background()) })
	must(t, os.RemoveAll(filepath.Join(f.path, "staged.app")))
	before := compositionSnapshot(t, f.root)
	_, ready, err := f.recoverMilestone(t, recoverPolicies{})
	var failure *executionapp.Failure
	var recovery *recovery.Failure
	if ready != nil || err == nil || !errors.As(err, &failure) && !errors.As(err, &recovery) {
		t.Fatal("an unrecognised pair was inspected as ready", ready, describe(err))
	}
	if !(recovery != nil && recovery.Code == "recovery_pair" && !recovery.Uncertain) && !(failure != nil && failure.Code == "recovery_pair" && !failure.Uncertain && !failure.Internal) {
		t.Fatal("not the clean recovery_pair refusal", describe(err))
	}
	f.unchanged(t, before)
	f.requireNoLaunch(t)
	f.physical(t, f.repo, "prepared")
}

// Without the recovery policy the Milestone cannot even inspect a relaunching
// recovery: no journal, entry or launch effect follows.
func TestMilestoneRecoverRelaunchWithoutAPolicyRefusesAtReadiness(t *testing.T) {
	f := newFakeRelaunchLifecycle(t)
	f.stage(t, func(native client.HelperInstallationRuntime) error { return native.Prepare(context.Background()) })
	before := compositionSnapshot(t, f.root)
	ready, err := func() (*executionapp.Readiness, error) {
		_, ready, err := f.recoverMilestone(t)
		return ready, err
	}()
	var failure *executionapp.Failure
	if ready != nil || !errors.As(err, &failure) || failure.Code != "recovery_policy_required" {
		t.Fatal("a policy-free recovery was inspected", ready, describe(err))
	}
	f.unchanged(t, before)
	f.requireNoLaunch(t)
	if _, err := os.Lstat(filepath.Join(f.path, "failed.app")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a refused recovery wrote an entry", err)
	}
}

// These witnesses run the application Milestone's relaunch end to end over the
// real installation runtime in the owner's slot (legacy) mode: a real apply to
// `verified`, the journal writes, the self measurement, the argument capability
// and the pre-launch image verification. Only three things are symbolic, as in
// the other composition witnesses: route/lease/admission, the OS launch seam
// (the unexported Config.open, which stands in for /usr/bin/open), and the
// measured self identity. They do not qualify LaunchServices or the selected
// helper.
//
// The shared-install path cannot run end to end here: its Applications parent
// must be root-owned (move.SharedApplicationsParent requires uid 0), so
// a non-root run cannot even apply into it. Canonical slot binding is covered
// by launchBound with synthetic paths.

// recordingOpen is the scripted stand-in for /usr/bin/open. It records every
// call and, like the production open, runs the operation fence before and after
// the child; err is what a nonzero status returns.
type recordingOpen struct {
	f         *relaunchLifecycle
	opens     int
	arguments [][]string
	phases    []string // journal phase observed at each open
	err       error
}

func (p *recordingOpen) open(ctx context.Context, _ time.Time, arguments []string, fence func(context.Context) error) error {
	p.opens++
	p.arguments = append(p.arguments, append([]string(nil), arguments...))
	p.phases = append(p.phases, p.f.diskPhase(p.f.t))
	if err := fence(ctx); err != nil {
		return err
	}
	if p.err != nil {
		return p.err
	}
	return fence(ctx)
}

// relaunchLifecycle is a lifecycle fixture whose target carries a scratch
// executable, with the launch capabilities recorded.
type relaunchLifecycle struct {
	*lifecycleFixture
	t    *testing.T
	fake *recordingOpen
	app  string // the installed image a launch must run

	measures, builds int
	atMeasure        []string
	atBuild          []string
	phases           []string // distinct journal phases seen by Reverify, in order
}

const relaunchSelfStart = "declared fixture helper birth"

// newRelaunchLifecycle builds the fixture over open, the stand-in for
// /usr/bin/open. exe is the target's executable: empty keeps the inert image,
// the gated native lane passes a real scratch program.
func newRelaunchLifecycle(t *testing.T, exe string, open func(*relaunchLifecycle) openFunc) *relaunchLifecycle {
	t.Helper()
	f := &relaunchLifecycle{lifecycleFixture: newLifecycleFixtureWithExecutable(t, newCompositionFixture(t), exe), t: t}
	f.app = filepath.Join(f.config.Files.Applications.Name(), "Farol.app")
	if open != nil {
		f.config.open = open(f)
	}
	original := f.config.Reverify
	f.config.Reverify = func(ctx context.Context, request release.HelperRequest) error {
		if err := original(ctx, request); err != nil {
			return err
		}
		if phase := f.diskPhase(t); phase != "" && (len(f.phases) == 0 || f.phases[len(f.phases)-1] != phase) {
			f.phases = append(f.phases, phase)
		}
		return nil
	}
	f.config.MeasureSelf = func(_ context.Context, until time.Time) (release.HelperSelfIdentity, error) {
		f.measures++
		f.atMeasure = append(f.atMeasure, f.diskPhase(t))
		if until.After(f.config.Until) {
			t.Fatal("measurement renewed the original bound")
		}
		return release.HelperSelfIdentity{PID: int64(os.Getpid()), ProcessStart: relaunchSelfStart}, nil
	}
	f.config.RelaunchArguments = func(_ context.Context, self release.HelperSelfIdentity) ([]string, error) {
		f.builds++
		f.atBuild = append(f.atBuild, f.diskPhase(t))
		app := f.app
		hint, err := protocol.JSONCodec{}.Relaunch(client.HelperRelaunchHint{
			OperationID: f.config.Request.OperationID, Action: f.config.Request.Action, Phase: "completed",
			BuildID: f.config.Request.Target.BuildID, Helper: self,
		})
		if err != nil {
			return nil, err
		}
		return []string{"/usr/bin/open", "-a", app, "--args", "--farol-installed-update-relaunch=" + string(hint)}, nil
	}
	return f
}

func newFakeRelaunchLifecycle(t *testing.T) *relaunchLifecycle {
	t.Helper()
	var recording *recordingOpen
	f := newRelaunchLifecycle(t, "", func(f *relaunchLifecycle) openFunc {
		recording = &recordingOpen{f: f}
		return recording.open
	})
	f.fake = recording
	return f
}

// relaunchRequest is the live (no closed proof) legacy-slot request.
func (f *relaunchLifecycle) relaunchRequest(action string, relaunch bool) release.HelperRequest {
	request := f.config.Request
	request.Action, request.Relaunch = action, relaunch
	location := "legacy"
	request.InstallLocation = &location
	f.config.Request, f.owner.request = request, request
	return request
}

func (f *relaunchLifecycle) prepare(t *testing.T, action string, relaunch bool) (*executionapp.Milestone, *executionapp.Readiness) {
	t.Helper()
	m, err := executionapp.NewMilestone(context.Background(), f.relaunchRequest(action, relaunch))
	must(t, err)
	ready, err := f.inspect(t, m)
	must(t, err)
	if ready == nil {
		t.Fatal("inspection produced no readiness")
	}
	return m, ready
}

// run executes with the very admitted runtime as the launch port, exactly as
// the boot composition does.
func (f *relaunchLifecycle) run(t *testing.T, m *executionapp.Milestone, ready *executionapp.Readiness) (*executionapp.Result, error) {
	t.Helper()
	var result *executionapp.Result
	err := withAdmittedInstallation(context.Background(), f.config, milestoneRoutes, func(native AdmittedInstallation) error {
		var runtime executionapp.AdmittedRuntime = native
		var e error
		result, e = m.Execute(context.Background(), runtime, ready, native)
		return e
	})
	return result, err
}

type relaunchHintWire struct {
	OperationID string `json:"operationId"`
	Action      string `json:"action"`
	Phase       string `json:"phase"`
	BuildID     string `json:"buildId"`
	Helper      struct {
		PID          int64  `json:"pid"`
		ProcessStart string `json:"processStart"`
	} `json:"helper"`
}

func relaunchHintOf(t *testing.T, argument string) (hint relaunchHintWire) {
	t.Helper()
	const prefix = "--farol-installed-update-relaunch="
	if !strings.HasPrefix(argument, prefix) {
		t.Fatal("not the relaunch hint", argument)
	}
	must(t, json.Unmarshal([]byte(strings.TrimPrefix(argument, prefix)), &hint))
	return hint
}

// describe unrolls a classified error chain so a failed witness names its cause.
func describe(err error) string {
	var parts []string
	var walk func(error)
	walk = func(e error) {
		for e != nil {
			switch v := e.(type) {
			case *release.HelperRecoveryFailure:
				parts = append(parts, "recovery:"+v.Code+"/"+v.Phase)
			case *executionapp.Failure:
				parts = append(parts, "failure:"+v.Code+"/"+v.Phase)
			default:
				parts = append(parts, e.Error())
			}
			switch v := e.(type) {
			case interface{ Unwrap() []error }:
				for _, c := range v.Unwrap() {
					walk(c)
				}
				return
			case interface{ Unwrap() error }:
				e = v.Unwrap()
			default:
				return
			}
		}
	}
	walk(err)
	return strings.Join(parts, " <- ")
}

func containsInOrder(got, want []string) bool {
	next := 0
	for _, g := range got {
		if next < len(want) && g == want[next] {
			next++
		}
	}
	return next == len(want)
}

func TestMilestoneRelaunchApplyCompletes(t *testing.T) {
	f := newFakeRelaunchLifecycle(t)
	var checked []string
	f.config.verifyExecutables = func(_ context.Context, until time.Time, path string) error {
		if until.After(f.config.Until) || f.diskPhase(t) != "launch_requested" || f.fake.opens != 0 {
			t.Fatal("signature verification escaped the original launch fence")
		}
		checked = append(checked, path)
		return nil
	}
	m, ready := f.prepare(t, "apply", true)
	result, err := f.run(t, m, ready)
	if err != nil {
		t.Fatal(describe(err))
	}
	if result == nil || *result != (executionapp.Result{Phase: "completed"}) {
		t.Fatal("verified apply with relaunch did not complete", result)
	}
	f.physical(t, f.repo, "completed")
	// The journal moved verified -> launch_requested -> completed, and each
	// launch step ran with launch_requested already durable.
	if want := []string{"verified", "launch_requested", "completed"}; !containsInOrder(f.phases, want) {
		t.Fatalf("journal order %v does not contain %v", f.phases, want)
	}
	if len(checked) != 1 || checked[0] != f.app {
		t.Fatalf("signature verification did not use the canonical installed slot: %q, want %q", checked, f.app)
	}
	if f.measures != 1 || f.builds != 1 || f.fake.opens != 1 {
		t.Fatal("measure, arguments and open must each run once", f.measures, f.builds, f.fake.opens)
	}
	for step, phases := range map[string][]string{"measure": f.atMeasure, "arguments": f.atBuild, "open": f.fake.phases} {
		if len(phases) != 1 || phases[0] != "launch_requested" {
			t.Fatalf("%s did not run at launch_requested: %v", step, phases)
		}
	}
	// The one open names the owner's slot and carries the protocol hint built
	// with phase "completed" and this helper's own identity.
	arguments := f.fake.arguments[0]
	if len(arguments) != 6 || arguments[0] != "/usr/bin/open" || arguments[1] != "-n" || arguments[2] != "-a" || arguments[3] != f.app || arguments[4] != "--args" {
		t.Fatalf("argv %q (image %s)", arguments, f.app)
	}
	hint := relaunchHintOf(t, arguments[5])
	if hint.OperationID != f.config.Request.OperationID || hint.Action != "apply" || hint.Phase != "completed" ||
		hint.BuildID != f.config.Request.Target.BuildID || hint.Helper.PID != int64(os.Getpid()) || hint.Helper.ProcessStart != relaunchSelfStart {
		t.Fatalf("hint %+v", hint)
	}
	if f.owner.retained() != nil {
		t.Fatal("a completed relaunch retained uncertainty", f.owner.retained())
	}
	lifecycleRequireTree(t, f.app, f.target)
	if _, err := os.Lstat(filepath.Join(f.path, "launch-Farol.app")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a legacy install published a private capture", err)
	}
}

// A clean returned nonzero open is the original launch_failed: the helper
// reports the launch_requested phase with the code, the journal keeps
// launch_requested and nothing is retained as unknown.
func TestMilestoneRelaunchCleanLaunchFailure(t *testing.T) {
	f := newFakeRelaunchLifecycle(t)
	f.fake.err = fail("launch_failed", false, false, errors.New("open exited with status 1"))
	m, ready := f.prepare(t, "apply", true)
	result, err := f.run(t, m, ready)
	if err != nil {
		t.Fatal(describe(err))
	}
	if result == nil || *result != (executionapp.Result{Phase: "launch_requested", Code: "launch_failed"}) {
		t.Fatal("clean launch failure was not reported", result)
	}
	f.physical(t, f.repo, "launch_requested")
	if f.fake.opens != 1 || f.owner.retained() != nil {
		t.Fatal("clean failure retried or retained uncertainty", f.fake.opens, f.owner.retained())
	}
}

// An open whose outcome is unknown (a timeout, a lost fence, an unclean child)
// keeps its uncertain classification: the journal stays launch_requested, it is
// never completed and never reported as the clean launch_failed.
func TestMilestoneRelaunchUnknownOpenOutcomeNeverCompletes(t *testing.T) {
	for name, cause := range map[string]error{
		"timeout":       context.DeadlineExceeded,
		"unclean child": errors.New("open exited without joined output"),
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakeRelaunchLifecycle(t)
			f.fake.err = fail("launch_failed", true, true, cause)
			m, ready := f.prepare(t, "apply", true)
			result, err := f.run(t, m, ready)
			var failure *executionapp.Failure
			if result != nil || !errors.As(err, &failure) {
				t.Fatal("an unknown open outcome did not fail", result, describe(err))
			}
			if failure.Code == "launch_failed" && !failure.Uncertain || failure.Phase == "completed" {
				t.Fatal("an unknown open outcome was reported as clean or complete", failure)
			}
			if got := f.diskPhase(t); got != "launch_requested" {
				t.Fatal("an unknown open outcome moved the journal to", got)
			}
			if f.fake.opens != 1 || !failure.Uncertain && f.owner.retained() == nil {
				t.Fatal("an unknown open outcome was neither uncertain nor retained", f.fake.opens, failure)
			}
		})
	}
}

// Rollback launches the accepted source from its restored absolute slot.
func TestMilestoneRelaunchRollbackLaunchesRestoredSource(t *testing.T) {
	f := newFakeRelaunchLifecycle(t)
	m, ready := f.prepare(t, "apply", false)
	result, err := f.run(t, m, ready)
	must(t, err)
	if result == nil || *result != (executionapp.Result{Phase: "verified"}) {
		t.Fatal("setup apply", result)
	}
	if f.measures != 0 || f.fake.opens != 0 {
		t.Fatal("a non-relaunch apply launched", f.measures, f.fake.opens)
	}
	// An unclean manual rollback restores the old app. Its first journal read
	// occurs at launch, before the helper publishes rollback_completed.
	f.config.QuitNote = "predecessor_drain_unconfirmed"
	f.config.open = func(ctx context.Context, until time.Time, args []string, fence func(context.Context) error) error {
		requirePredecessorCompatibleJournal(t, f.path, "rollback_launch_requested")
		return f.fake.open(ctx, until, args, fence)
	}
	m, ready = f.prepare(t, "rollback", true)
	result, err = f.run(t, m, ready)
	if err != nil {
		t.Fatal(describe(err))
	}
	if result == nil || *result != (executionapp.Result{Phase: "rollback_completed"}) {
		t.Fatal("rollback with relaunch did not complete", result)
	}
	f.physical(t, f.repo, "rollback_completed")
	requirePredecessorCompatibleJournal(t, f.path, "rollback_completed")
	if f.measures != 1 || f.builds != 0 || f.fake.opens != 1 || f.fake.arguments[0][1] != "-n" || f.fake.arguments[0][3] != f.app {
		t.Fatal("restored source did not launch once", f.measures, f.builds, f.fake.opens)
	}
	hint := relaunchHintOf(t, f.fake.arguments[0][5])
	if hint.BuildID != f.config.Request.Source.BuildID || hint.Phase != "rollback_completed" {
		t.Fatal("wrong source launch hint", hint)
	}
	lifecycleRequireTree(t, f.app, f.source)
}

// A missing capability refuses with nothing opened. The journal has already
// moved to launch_requested, so the stage is retained for reconciliation rather
// than reported complete.
func TestMilestoneRelaunchWithoutCapabilitiesRefusesBeforeOpen(t *testing.T) {
	for name, disable := range map[string]func(*relaunchLifecycle){
		"missing self measurement":    func(f *relaunchLifecycle) { f.config.MeasureSelf = nil },
		"missing argument capability": func(f *relaunchLifecycle) { f.config.RelaunchArguments = nil },
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakeRelaunchLifecycle(t)
			disable(f)
			m, ready := f.prepare(t, "apply", true)
			result, err := f.run(t, m, ready)
			var failure *executionapp.Failure
			if result != nil || !errors.As(err, &failure) {
				t.Fatal("launch without a capability succeeded", result, describe(err))
			}
			if f.fake.opens != 0 {
				t.Fatal("a launch was attempted", f.fake.opens)
			}
			if got := f.diskPhase(t); got != "launch_requested" {
				t.Fatal("journal phase", got)
			}
		})
	}
}

// A compromised argument builder cannot redirect the verified slot to a
// private GUI image. The launch intent is retained and open is never called.
func TestMilestoneRelaunchRejectsPrivateGUIPath(t *testing.T) {
	f := newFakeRelaunchLifecycle(t)
	f.config.RelaunchArguments = func(_ context.Context, _ release.HelperSelfIdentity) ([]string, error) {
		private := filepath.Join(f.path, "launch-Farol.app")
		return []string{"/usr/bin/open", "-a", private, "--args", "--farol-installed-update-relaunch={}"}, nil
	}
	m, ready := f.prepare(t, "apply", true)
	result, err := f.run(t, m, ready)
	var refusal *executionapp.Failure
	if result != nil || !errors.As(err, &refusal) || refusal.Code != "launch_image_unconfirmed" {
		t.Fatalf("private image was not refused: result=%+v error=%v", result, describe(err))
	}
	if f.fake.opens != 0 || f.diskPhase(t) != "launch_requested" {
		t.Fatalf("private image was opened or intent lost: opens=%d phase=%s", f.fake.opens, f.diskPhase(t))
	}
	if _, statErr := os.Lstat(filepath.Join(f.path, "launch-Farol.app")); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatal("private GUI was created", statErr)
	}
}

func TestMilestoneRelaunchRefusesInvalidInstalledExecutableSignature(t *testing.T) {
	f := newFakeRelaunchLifecycle(t)
	checked := 0
	f.config.verifyExecutables = func(_ context.Context, _ time.Time, slot string) error {
		checked++
		if slot != f.app || f.diskPhase(t) != "launch_requested" {
			t.Fatal("signature check did not inspect the installed slot under launch intent", slot)
		}
		return &release.HelperRecoveryFailure{Code: "launch_signature_refused", Phase: "refused"}
	}
	m, ready := f.prepare(t, "apply", true)
	result, err := f.run(t, m, ready)
	var failure *executionapp.Failure
	if result != nil || !errors.As(err, &failure) || failure.Code != "launch_signature_refused" {
		t.Fatalf("invalid executable launched or completed: result=%+v error=%v", result, describe(err))
	}
	if checked != 1 || f.fake.opens != 0 || f.diskPhase(t) != "launch_requested" {
		t.Fatalf("signature refusal lost the launch intent: checks=%d opens=%d phase=%s", checked, f.fake.opens, f.diskPhase(t))
	}
}

func TestMilestoneRelaunchRefusesChangedCanonicalSlotAtOpenFence(t *testing.T) {
	f := newFakeRelaunchLifecycle(t)
	var launched bool
	f.config.open = func(ctx context.Context, _ time.Time, _ []string, fence func(context.Context) error) error {
		// A cooperative writer that changes the named slot before the final
		// open fence must not be mistaken for the previously verified image.
		if err := os.WriteFile(filepath.Join(f.app, "Contents/Info.plist"), []byte("changed before open"), 0644); err != nil {
			return err
		}
		if err := fence(ctx); err != nil {
			return err
		}
		launched = true
		return nil
	}
	m, ready := f.prepare(t, "apply", true)
	result, err := f.run(t, m, ready)
	if err == nil || result != nil || launched || f.diskPhase(t) != "launch_requested" {
		t.Fatalf("changed canonical slot launched or completed: result=%+v error=%v launched=%t phase=%s", result, describe(err), launched, f.diskPhase(t))
	}
}

// Without a launch port the Milestone refuses before it writes anything past
// verified: nothing is journalled, measured or opened.
func TestMilestoneRelaunchWithoutALaunchPortRefusesBeforeAnyLaunchEffect(t *testing.T) {
	f := newFakeRelaunchLifecycle(t)
	m, ready := f.prepare(t, "apply", true)
	var result *executionapp.Result
	err := withAdmittedInstallation(context.Background(), f.config, milestoneRoutes, func(native AdmittedInstallation) error {
		var e error
		result, e = m.Execute(context.Background(), native, ready, nil)
		return e
	})
	var failure *executionapp.Failure
	if result != nil || !errors.As(err, &failure) || failure.Code != "launch_unavailable" || !failure.Uncertain {
		t.Fatal("launch without a port was not refused", result, describe(err))
	}
	if got := f.diskPhase(t); got != "verified" || f.fake.opens != 0 || f.measures != 0 {
		t.Fatal("launch effect without a port", got, f.fake.opens, f.measures)
	}
}

func TestPostSwapContentMismatchRollsBackAndRelaunchesPrevious(t *testing.T) {
	f := newFakeRelaunchLifecycle(t)
	m, ready := f.prepare(t, "apply", true)
	reverify := f.config.Reverify
	changed := false
	f.config.Reverify = func(ctx context.Context, request release.HelperRequest) error {
		if err := reverify(ctx, request); err != nil {
			return err
		}
		if !changed && f.diskPhase(t) == "new_installed" {
			changed = true
			return os.WriteFile(filepath.Join(f.app, "Contents/Info.plist"), []byte("invalid target content"), 0644)
		}
		return nil
	}
	result, err := f.run(t, m, ready)
	if err != nil {
		t.Fatal(describe(err))
	}
	if !changed || result == nil || result.Phase != "rollback_completed" || result.Code != "target_verification" || f.fake.opens != 1 || f.fake.arguments[0][1] != "-n" || f.fake.arguments[0][3] != f.app {
		t.Fatal(result, f.fake.arguments)
	}
	lifecycleRequireTree(t, f.app, f.source)
	f.physical(t, f.repo, "rollback_completed")
}

func TestSidecarPostSwapCompensationRelaunchesPrevious(t *testing.T) {
	f := newFakeRelaunchLifecycle(t)
	mode := "sidecar-only"
	f.config.Request.RelaunchPresentation = &mode
	m, ready := f.prepare(t, "apply", true)
	reverify := f.config.Reverify
	changed := false
	f.config.Reverify = func(ctx context.Context, request release.HelperRequest) error {
		if err := reverify(ctx, request); err != nil {
			return err
		}
		if !changed && f.diskPhase(t) == "new_installed" {
			changed = true
			return os.WriteFile(filepath.Join(f.app, "Contents/Info.plist"), []byte("invalid target content"), 0644)
		}
		return nil
	}
	result, err := f.run(t, m, ready)
	if err != nil {
		t.Fatal(describe(err))
	}
	if !changed || result == nil || result.Phase != "rollback_completed" || result.Code != "target_verification" || f.fake.opens != 1 || f.fake.arguments[0][1] != "-n" || f.fake.arguments[0][3] != f.app {
		t.Fatal(result, f.fake.arguments)
	}
	if len(f.fake.arguments[0]) != 8 || f.fake.arguments[0][6] != "--preview-window-mode=secondary-visible" || f.fake.arguments[0][7] != "--sidecar-display-only" {
		t.Fatal("compensation dropped Sidecar", f.fake.arguments)
	}
	lifecycleRequireTree(t, f.app, f.source)
	f.physical(t, f.repo, "rollback_completed")
}

func TestPostSwapMetadataOnlyChangeVerifiesAndRelaunchesTarget(t *testing.T) {
	f := newFakeRelaunchLifecycle(t)
	m, ready := f.prepare(t, "apply", true)
	reverify := f.config.Reverify
	changed := false
	f.config.Reverify = func(ctx context.Context, request release.HelperRequest) error {
		if err := reverify(ctx, request); err != nil {
			return err
		}
		if !changed && f.diskPhase(t) == "new_installed" {
			changed = true
			stamp := time.Now().Add(time.Hour)
			return os.Chtimes(f.app, stamp, stamp)
		}
		return nil
	}
	result, err := f.run(t, m, ready)
	if err != nil {
		t.Fatal(describe(err))
	}
	if !changed || result == nil || result.Phase != "completed" || f.fake.opens != 1 {
		t.Fatal(result, f.fake.arguments)
	}
	lifecycleRequireTree(t, f.app, f.target)
}

// Scratch executables are tiny non-GUI Go programs built by the test run for
// the gated native lane only. They sleep, hold no state and are only ever
// started by a test that kills the exact pid it started.
var scratch struct {
	mu    sync.Mutex
	dir   string
	built map[string]string
}

func TestMain(m *testing.M) {
	code := m.Run()
	scratch.mu.Lock()
	if scratch.dir != "" {
		_ = os.RemoveAll(scratch.dir)
	}
	scratch.mu.Unlock()
	os.Exit(code)
}

const scratchSource = `package main


var id = "unset"

func main() { _ = id; time.Sleep(10 * time.Minute) }
`

// scratchExecutable builds, once per id, a sleeping executable for the host.
func scratchExecutable(t *testing.T, id string) string {
	t.Helper()
	if stdruntime.GOOS != "darwin" {
		t.Skip("scratch Mach-O fixtures need Darwin")
	}
	goTool, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go tool unavailable")
	}
	scratch.mu.Lock()
	defer scratch.mu.Unlock()
	if scratch.dir == "" {
		dir, err := os.MkdirTemp("", "farol-launch-scratch-")
		must(t, err)
		scratch.dir, scratch.built = dir, make(map[string]string)
	}
	if path, ok := scratch.built[id]; ok {
		return path
	}
	dir := filepath.Join(scratch.dir, hex.EncodeToString([]byte(id)))
	must(t, os.Mkdir(dir, 0700))
	must(t, os.WriteFile(filepath.Join(dir, "main.go"), []byte(scratchSource), 0600))
	must(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module scratch\n\ngo 1.26\n"), 0600))
	path := filepath.Join(dir, "scratch")
	build := exec.Command(goTool, "build", "-o", path, "-ldflags", "-X main.id="+id, ".")
	build.Dir = dir
	build.Env = append(os.Environ(), "GOOS=darwin", "GOARCH="+stdruntime.GOARCH, "CGO_ENABLED=0", "GOFLAGS=", "GOTOOLCHAIN=local", "GOPROXY=off", "GO111MODULE=on")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("scratch build failed: %v\n%s", err, out)
	}
	scratch.built[id] = path
	return path
}

func copyFile(t *testing.T, from, to string, mode os.FileMode) {
	t.Helper()
	in, err := os.Open(from)
	must(t, err)
	defer in.Close()
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	must(t, err)
	_, err = io.Copy(out, in)
	must(t, err)
	must(t, out.Sync())
	must(t, out.Close())
}

// treeDigest independently reproduces the application tree digest for the
// plain files and directories of a scratch bundle. It is checked by the real
// verifier, which refuses the fixture when the two disagree.
func treeDigest(t *testing.T, root string) string {
	t.Helper()
	h := sha256.New()
	h.Write([]byte("farol.tree-digest/v2\x00"))
	put32 := func(n int) {
		var b [4]byte
		binary.BigEndian.PutUint32(b[:], uint32(n))
		h.Write(b[:])
	}
	var walk func(dir, prefix string)
	walk = func(dir, prefix string) {
		entries, err := os.ReadDir(dir)
		must(t, err)
		for _, entry := range entries {
			path := prefix + entry.Name()
			var st syscall.Stat_t
			must(t, syscall.Lstat(filepath.Join(dir, entry.Name()), &st))
			put32(len(path))
			h.Write([]byte(path))
			switch st.Mode & syscall.S_IFMT {
			case syscall.S_IFDIR:
				h.Write([]byte{'d'})
				put32(int(st.Mode & 07777))
				walk(filepath.Join(dir, entry.Name()), path+"/")
			case syscall.S_IFREG:
				h.Write([]byte{'f'})
				put32(int(st.Mode & 07777))
				data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
				must(t, err)
				sum := sha256.Sum256(data)
				h.Write(sum[:])
			default:
				t.Fatal("unsupported scratch entry")
			}
		}
	}
	walk(root, "")
	return hex.EncodeToString(h.Sum(nil))
}

// writeBundle installs a scratch application bundle whose only executable is a
// copy of exe (an inert file when exe is empty). Identity documents are the
// original-helper vectors, which pass the real identity policy for version
// 1.2.3-preview.4.
func writeBundle(t *testing.T, path, exe string) {
	t.Helper()
	for _, dir := range []string{"Contents/MacOS", "Contents/Resources/app"} {
		must(t, os.MkdirAll(filepath.Join(path, dir), 0700))
	}
	for _, document := range []struct{ from, to string }{{"oracle.xml", "Contents/Info.plist"}, {"oracle.json", "Contents/Resources/app/build-identity.json"}} {
		data, err := os.ReadFile(filepath.Join("..", "identity", "testdata", document.from))
		must(t, err)
		must(t, os.WriteFile(filepath.Join(path, document.to), data, 0600))
	}
	if exe == "" {
		must(t, os.WriteFile(filepath.Join(path, "Contents/MacOS/Sleeper"), []byte("inert"), 0700))
		return
	}
	copyFile(t, exe, filepath.Join(path, "Contents/MacOS/Sleeper"), 0700)
}

// openFunc is the shape of Config.open.
type openFunc = func(ctx context.Context, until time.Time, arguments []string, fence func(context.Context) error) error

// relaunchFixture is a disposable slot-mode install: the real journal at
// launch_requested, a scratch bundle that passes the real tree and identity
// verification, and the protocol-built relaunch arguments.
type relaunchFixture struct {
	*compositionFixture
	app  string
	self release.HelperSelfIdentity
}

func newRelaunchFixture(t *testing.T, open openFunc, exe string) *relaunchFixture {
	t.Helper()
	f := newCompositionFixtureAt(t, t.TempDir())
	app := filepath.Join(f.config.Files.Applications.Name(), "Farol.app")
	writeBundle(t, app, exe)
	nonce := make([]byte, 8)
	_, err := rand.Read(nonce)
	must(t, err)
	request := f.config.Request
	request.Schema, request.Action, request.Home = "farol.installed-update/1", "apply", f.root
	build := func(digest string) release.HelperBuild {
		return release.HelperBuild{Digest: digest, Version: "1.2.3-preview.4", BuildID: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}
	}
	request.Source = build("6fffca33b1a4831aecd152a758c4b819e7cc60a844afda73b906b874a8d3f6f3")
	request.Target = build(treeDigest(t, app))
	request.Drain = release.HelperDrain{Status: "reconciled", AcceptedSource: request.Source.BuildID, AcceptedTarget: request.Target.BuildID}
	request.PID, request.ProcessStart, request.WaitSeconds = 123, "symbolic-process-start", 30
	must(t, f.repo.Close())
	f.owner.request, f.config.Request = request, request
	f.repo = f.open(t)
	f.config.Journal = f.repo
	f.put(t, f.encoded(t, "launch_requested"))
	rf := &relaunchFixture{compositionFixture: f, app: app,
		self: release.HelperSelfIdentity{PID: int64(os.Getpid()), ProcessStart: "scratch-" + hex.EncodeToString(nonce)}}
	f.config.MeasureSelf = func(context.Context, time.Time) (release.HelperSelfIdentity, error) { return rf.self, nil }
	f.config.RelaunchArguments = func(_ context.Context, self release.HelperSelfIdentity) ([]string, error) {
		hint, err := protocol.JSONCodec{}.Relaunch(client.HelperRelaunchHint{OperationID: request.OperationID, Action: request.Action, Phase: "completed", BuildID: request.Target.BuildID, Helper: self})
		if err != nil {
			return nil, err
		}
		return []string{"/usr/bin/open", "-a", app, "--args", "--farol-installed-update-relaunch=" + string(hint)}, nil
	}
	f.config.open = open
	return rf
}

func (f *relaunchFixture) phase(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(f.path, "journal.json"))
	must(t, err)
	var wire struct{ Phase string }
	must(t, json.Unmarshal(data, &wire))
	return wire.Phase
}

// recoveryFailure requires err to be a classified recovery failure.
func recoveryFailure(t *testing.T, err error) *release.HelperRecoveryFailure {
	t.Helper()
	var failure *release.HelperRecoveryFailure
	if !errors.As(err, &failure) || failure == nil {
		t.Fatalf("not a classified recovery failure: %v", err)
	}
	return failure
}
