package container

// CPU composition only: existing memory journal, publication, net.Pipe Client
// and scratch descriptor double. No OpenTaskProfile, native filesystem, provider,
// app, profile, build or live execution is performed by these tests.
import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/chat/app/ports/repo"
	chathandoff "github.com/legrch/farol/modules/chat/app/services/handoff"
	chatlifecycle "github.com/legrch/farol/modules/chat/app/services/lifecycle"
	browserdesktop "github.com/legrch/farol/modules/chat/desktop/browser"
	"github.com/legrch/farol/modules/chat/domain/handoff"
	"github.com/legrch/farol/modules/chat/domain/journal"
	"github.com/legrch/farol/modules/chat/domain/owner"
	"github.com/legrch/farol/modules/chat/infra/browser"
	chatcodec "github.com/legrch/farol/modules/chat/infra/codec"
	"github.com/legrch/farol/modules/chat/infra/gate"
	"github.com/legrch/farol/modules/chat/infra/intent"
	"github.com/legrch/farol/modules/chat/infra/result"
	"github.com/legrch/farol/modules/task/app/ports/capability"
	"github.com/legrch/farol/modules/task/app/ports/peer"
	storeport "github.com/legrch/farol/modules/task/app/ports/store"
	profilesvc "github.com/legrch/farol/modules/task/app/services/profile"
	"github.com/legrch/farol/modules/task/contracts/thread"
	"github.com/legrch/farol/modules/task/desktop/delegation"
	"github.com/legrch/farol/modules/task/domain/task"
	codexclient "github.com/legrch/farol/modules/task/infra/clients/codex"
	"github.com/legrch/farol/modules/task/infra/scratch"
	"github.com/legrch/farol/pkg/profile"
)

// In-memory scratch system: no files, native descriptors or scratch allocation
// by the host OS. The mechanism's own cases live with the Task scratch package.
type taskScratchEntry struct {
	parent int
	name   string
}

type taskScratchDouble struct {
	meta        map[int]profile.Metadata
	entries     map[taskScratchEntry]int
	paths       map[int]string
	calls       []string
	closeErrors map[int]bool
	childName   string
}

var _ scratch.System = (*taskScratchDouble)(nil)

func newTaskScratchDouble() *taskScratchDouble {
	m := func(inode uint64, uid, mode uint32) profile.Metadata {
		return profile.Metadata{Device: 7, Inode: inode, UID: uid, Mode: profile.DirectoryType | mode}
	}
	return &taskScratchDouble{
		meta:        map[int]profile.Metadata{0: m(1, 0, 0755), 1: m(2, 0, 0755), 2: m(3, 501, 0700)},
		entries:     map[taskScratchEntry]int{{0, "app"}: 1, {1, "tmp"}: 2},
		paths:       map[int]string{0: "/", 1: "/app", 2: "/app/tmp"},
		closeErrors: map[int]bool{}, childName: "farol-codex-read-" + strings.Repeat("a", 32),
	}
}

func (d *taskScratchDouble) call(op string) { d.calls = append(d.calls, op) }

func (*taskScratchDouble) Uid() uint32 { return 501 }

func (d *taskScratchDouble) OpenRoot() (int, error) {
	d.call("openRoot")
	return 0, nil
}

func (d *taskScratchDouble) OpenDirectory(p int, n string) (int, error) {
	d.call("openDirectory")
	fd, ok := d.entries[taskScratchEntry{p, n}]
	if !ok {
		return -1, errors.New("CPU absent")
	}
	return fd, nil
}

func (d *taskScratchDouble) Stat(fd int) (profile.Metadata, error) {
	d.call("stat")
	return d.meta[fd], nil
}

func (d *taskScratchDouble) StatRoot() (profile.Metadata, error) {
	d.call("statRoot")
	return d.meta[0], nil
}

func (d *taskScratchDouble) StatEntry(p int, n string) (profile.Metadata, error) {
	d.call("statEntry")
	if n == ".." {
		// Every pinned descriptor here is numbered one above its parent's.
		return d.meta[p-1], nil
	}
	fd, ok := d.entries[taskScratchEntry{p, n}]
	if !ok {
		return profile.Metadata{}, errors.New("CPU absent")
	}
	return d.meta[fd], nil
}

func (d *taskScratchDouble) PhysicalPath(fd int) (string, error) {
	d.call("physical")
	return d.paths[fd], nil
}

func (d *taskScratchDouble) Close(fd int) error {
	d.call("close")
	if d.closeErrors[fd] {
		return errors.New("CPU unknown close")
	}
	return nil
}

func (d *taskScratchDouble) Name() (string, error) {
	d.call("name")
	return d.childName, nil
}

func (d *taskScratchDouble) Mkdir(p int, n string) error {
	d.call("mkdir")
	key := taskScratchEntry{p, n}
	if _, ok := d.entries[key]; ok {
		return errors.New("CPU collision; never adopt")
	}
	d.meta[3] = profile.Metadata{Device: 7, Inode: 4, UID: 501, Mode: profile.DirectoryType | 0700}
	d.entries[key] = 3
	d.paths[3] = d.paths[p] + "/" + n
	return nil
}

func (d *taskScratchDouble) Empty(int) error {
	d.call("empty")
	return nil
}

type NativeCodexReadSelection = delegation.ReadLaunch

// codexReadProfiles is the composed selected-read source with its opening
// scripted and the lifetime it opened observed.
type codexReadProfiles struct {
	*profilesvc.Reads
	open    func() (*TaskProfile, error)
	profile *TaskProfile
}

func newCodexReadProfiles(input PublishedCodexReadSource, open func() (*TaskProfile, error)) *codexReadProfiles {
	p := &codexReadProfiles{open: open}
	p.Reads = newTaskReads(input.Current, input.read(), func() (*TaskProfile, error) {
		opened, err := p.open()
		p.profile = opened
		return opened, err
	})
	return p
}

// Observes the context the service opens its source under.
type nativeReadOpening struct {
	*codexReadProfiles
	lifetime context.Context
}

func (p *nativeReadOpening) OpenSelected(ctx context.Context) (capability.SelectedSource, error) {
	p.lifetime = ctx
	return p.codexReadProfiles.OpenSelected(ctx)
}

// Observes the one scratch close, which ends the original cleanup.
type nativeReadDirectory struct {
	storeport.SelectedDirectory
	budget   context.Context
	released chan struct{}
}

func (d *nativeReadDirectory) Close(ctx context.Context, joins storeport.SelectedJoins) error {
	d.budget = ctx
	defer close(d.released)
	return d.SelectedDirectory.Close(ctx, joins)
}

type nativeCodexReadFixture struct {
	source    *taskReadSourceFixture
	dirs      *taskScratchDouble
	scratch   *scratch.Resource
	directory *nativeReadDirectory
	profiles  *codexReadProfiles
	opening   *nativeReadOpening
	run       *nativeRuntime
	opens     atomic.Int32
}

func (f *nativeCodexReadFixture) close() error { return f.run.closeCodexRead() }

func newNativeCodexReadFixture(t *testing.T) *nativeCodexReadFixture {
	t.Helper()
	f := &nativeCodexReadFixture{source: newTaskReadSourceFixture(t), dirs: newTaskScratchDouble()}
	input := f.source.input
	input.HostID = "codex"
	// Script only the trusted launcher mapping and CPU scratch physical spelling.
	f.source.publication.f.task.pipe.selection.Binding.HostID = input.HostID
	f.source.publication.f.task.pipe.selection.ScratchRoot = "/app/tmp/" + f.dirs.childName
	f.scratch = scratch.NewWith("/app/tmp", f.dirs)
	f.directory = &nativeReadDirectory{SelectedDirectory: scratch.Selected{Resource: f.scratch}, released: make(chan struct{})}
	f.profiles = newCodexReadProfiles(input, func() (*TaskProfile, error) {
		f.opens.Add(1)
		return f.source.publication.f.profile, nil
	})
	f.opening = &nativeReadOpening{codexReadProfiles: f.profiles}
	f.run = &nativeRuntime{owners: owners{codexRead: newCodexRead(context.Background(), f.directory, f.opening)}}
	t.Cleanup(func() { _ = f.close() })
	return f
}

type nativeReadAnswer struct {
	out *thread.Response
	err error
}

// Carries the late response beside its original error, so neither hides the other.
func nativeReadLate(f *nativeCodexReadFixture) <-chan nativeReadAnswer {
	done := make(chan nativeReadAnswer, 1)
	go func() {
		out, err := f.run.ReadSelectedCodex(context.Background(), thread.Request{IncludeResult: true})
		done <- nativeReadAnswer{out, err}
	}()
	return done
}

func nativeReadCode(t *testing.T, out *thread.Response, err error, code string) {
	t.Helper()
	var failure *thread.Failure
	if out != nil || !errors.As(err, &failure) || failure.Code != code {
		t.Fatalf("expected nil output and %s, got %+v, %v", code, out, err)
	}
}

func nativeReadAwait(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatal("CPU original did not reach its expected boundary")
	}
}

const nativeReadBudget = 2 * time.Second

func nativeReadRetention(s *scratch.Resource) scratch.Retention { return s.Retention() }

func TestNativeCodexReadTrustedSelectionAndNilRemainInert(t *testing.T) {
	for _, in := range []NativeCodexReadSelection{
		{HostID: "other", TrustedTemp: "/app/tmp"}, {HostID: "codex", TrustedTemp: "relative"},
		{HostID: "codex", TrustedTemp: "/app/../tmp"}, {HostID: "codex", TrustedTemp: "/"},
	} {
		if in.Valid() {
			t.Fatal("crossed launcher selection accepted", in)
		}
		// This validation runs before ANY native runtime construction.
		if r, err := NewNativeRuntime(context.Background(), NativeLaunch{CodexRead: &in}, "generation", BuildID); r != nil || err == nil {
			t.Fatal("invalid selection reached native startup")
		}
	}
	if !(NativeCodexReadSelection{HostID: "codex", TrustedTemp: "/app/tmp"}).Valid() {
		t.Fatal("explicit codex slot rejected")
	}
	r := &nativeRuntime{}
	out, err := r.ReadSelectedCodex(context.Background(), thread.Request{})
	nativeReadCode(t, out, err, "TASK_UNAVAILABLE")
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestNativeCodexReadLazyOnceRetainsOriginalProfileScratchAndReader(t *testing.T) {
	f := newNativeCodexReadFixture(t)
	if f.opens.Load() != 0 || f.source.factories.Load() != 0 || len(f.dirs.calls) != 0 {
		t.Fatal("construction opened a resource")
	}
	const callers = 8
	done := make(chan error, callers)
	for i := 0; i < callers; i++ {
		go func() {
			out, err := f.run.ReadSelectedCodex(context.Background(), thread.Request{IncludeResult: true})
			if err == nil && (out == nil || out.Retained || out.Source != "stored" || out.Snapshot != "non_atomic" || out.ResultEvidence != "provider_history" || out.Text != "retained turn-1") {
				err = errors.New("provider read was misclassified as retained or result opt-in was lost")
			}
			done <- err
		}()
	}
	for i := 0; i < callers; i++ {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	out, err := f.run.ReadSelectedCodex(context.Background(), thread.Request{})
	if err != nil || out == nil || out.Text != "" || f.profiles.profile != f.source.publication.f.profile || f.opens.Load() != 1 || f.source.factories.Load() != 1 || f.source.publication.f.task.pipe.launches.Load() != 1 {
		t.Fatal("lazy owner replaced an original or lost opt-in", out, err)
	}
	allocations := 0
	for _, call := range f.dirs.calls {
		if call == "mkdir" {
			allocations++
		}
	}
	if allocations != 1 {
		t.Fatal("scratch was replaced", allocations)
	}
	f.source.noAdmission(t)
	if err := f.close(); err != nil {
		t.Fatal("original cleanup failed", err)
	}
	retained := nativeReadRetention(f.scratch)
	if !retained.Created || !retained.Qualified || !retained.Released || f.dirs.entries[taskScratchEntry{2, f.dirs.childName}] != 3 || f.source.publication.f.closed.Load() != 1 {
		t.Fatal("original resources were removed, leaked or closed twice", retained)
	}
}

func TestNativeCodexReadCurrentWithdrawalAndChangedExactReferenceFenceDisclosure(t *testing.T) {
	for _, phase := range []string{"before-io", "after-io"} {
		for _, change := range []string{"withdrawal", "thread", "turn", "model", "socket", "server-home", "unknown"} {
			t.Run(phase+"/"+change, func(t *testing.T) {
				f := newNativeCodexReadFixture(t)
				p := f.source.publication
				var changed atomic.Bool
				f.source.verifier.hook = func(context.Context) error {
					if phase == "after-io" && p.f.task.pipe.count("thread/items/list") == 0 {
						return nil
					}
					if changed.Swap(true) {
						return nil
					}
					if change == "withdrawal" {
						_, err := p.ingress.Deactivate(context.Background(), "native-read-withdraw")
						return err
					}
					mutateTaskReadPublication(p, func(a *codexclient.AuthoritySnapshot, ref *peer.TaskPublicationRead) {
						switch change {
						case "thread":
							ref.ThreadID = "other-thread"
						case "turn":
							ref.TurnID = "other-turn"
						case "model":
							a.Selection.Binding.Model = "other-model"
						case "socket":
							a.Selection.SocketPath = "/other/socket"
						case "server-home":
							a.Selection.ExpectedCodexHome = "/other/home"
						case "unknown":
							a.State = codexclient.AuthorityUnknown
						}
					})
					return nil
				}
				out, err := f.run.ReadSelectedCodex(context.Background(), thread.Request{IncludeResult: true})
				var failure *thread.Failure
				if out != nil || !errors.As(err, &failure) || !changed.Load() {
					t.Fatal("changed authority disclosed a result", out, err)
				}
				if phase == "before-io" && p.f.task.pipe.launches.Load() != 0 || phase == "after-io" && p.f.task.pipe.count("thread/items/list") == 0 {
					t.Fatal("CPU boundary did not exercise the specified phase")
				}
				if f.opens.Load() != 1 || f.source.factories.Load() != 1 {
					t.Fatal("current authority change replaced original")
				}
				f.source.noAdmission(t)
			})
		}
	}
}

func TestNativeCodexReadUnknownOpeningRetainsOriginalAndBlocksPrepareAndACK(t *testing.T) {
	f := newNativeCodexReadFixture(t)
	f.profiles.open = func() (*TaskProfile, error) {
		f.opens.Add(1)
		return f.source.publication.f.profile, task.ErrUnknown
	}
	for i := 0; i < 2; i++ {
		out, err := f.run.ReadSelectedCodex(context.Background(), thread.Request{})
		nativeReadCode(t, out, err, "TASK_OBSERVATION_UNKNOWN")
	}
	if f.opens.Load() != 1 || f.profiles.profile != f.source.publication.f.profile || len(f.dirs.calls) != 0 || f.source.factories.Load() != 0 {
		t.Fatal("unknown opening replaced or lost the original")
	}
	if err := f.close(); !errors.Is(err, task.ErrUnknown) || f.source.publication.f.closed.Load() != 1 {
		t.Fatal("unknown opening became known cleanup", err)
	}
	// Real retirement handlers with CPU retained state. All later Chat/repository
	// dependencies are nil: reaching one would fail, proving the cleanup gate wins.
	f.run.retirement = (&chatArea{freeze: f.run.freezeForRetirement, release: f.run.closeCodexRead}).retirement()
	prepared := retirementCall(t, f.run, "core.retirement.prepare", wire.CoreRetirementPrepare{HandoffId: "handoff-1"})
	if prepared.Status != "unknown" || prepared.Code != "NATIVE_RETIREMENT_UNKNOWN" {
		t.Fatal("unknown original cleanup reached Chat prepare", prepared)
	}
	// A publication that exists is not acknowledged over that same reader either.
	published, store, publication := nativeReadPublished(t)
	published.run.codexRead = f.run.codexRead
	ack := retirementCall(t, published.run, "core.retirement.ack", wire.CoreRetirementACK{HandoffId: publication.HandoffId, ReceiptDigest: publication.ReceiptDigest})
	if ack.Status != "unknown" || ack.Code != "NATIVE_RETIREMENT_UNKNOWN" || store.publishes != 1 {
		t.Fatal("unknown original cleanup reached Chat ACK", ack, store.publishes)
	}
}

func TestNativeCodexReadCloseBeforeLazyOpeningAndDuringOriginalOpening(t *testing.T) {
	t.Run("unopened", func(t *testing.T) {
		f := newNativeCodexReadFixture(t)
		if err := f.close(); err != nil {
			t.Fatal(err)
		}
		out, err := f.run.ReadSelectedCodex(context.Background(), thread.Request{})
		nativeReadCode(t, out, err, "TASK_UNAVAILABLE")
		if f.opens.Load() != 0 || f.source.factories.Load() != 0 || len(f.dirs.calls) != 0 {
			t.Fatal("closed lazy owner opened resources")
		}
	})
	t.Run("opening", func(t *testing.T) {
		f := newNativeCodexReadFixture(t)
		entered, release := make(chan struct{}), make(chan struct{})
		var released sync.Once
		t.Cleanup(func() { released.Do(func() { close(release) }) })
		f.profiles.open = func() (*TaskProfile, error) {
			f.opens.Add(1)
			close(entered)
			<-release
			return f.source.publication.f.profile, task.ErrUnknown
		}
		readDone := make(chan error, 1)
		go func() {
			_, err := f.run.ReadSelectedCodex(context.Background(), thread.Request{})
			readDone <- err
		}()
		nativeReadAwait(t, entered)
		closed := make(chan error, 1)
		go func() { closed <- f.close() }()
		nativeReadAwait(t, f.opening.lifetime.Done())
		select {
		case err := <-closed:
			t.Fatal("original opening was not joined", err)
		default:
		}
		released.Do(func() { close(release) })
		if err := <-closed; !errors.Is(err, task.ErrUnknown) {
			t.Fatal("unknown original opening became known", err)
		}
		if err := <-readDone; err == nil {
			t.Fatal("late original opening disclosed data")
		}
		if f.profiles.profile != f.source.publication.f.profile || f.opens.Load() != 1 || f.source.publication.f.closed.Load() != 1 {
			t.Fatal("opening race lost original ownership")
		}
	})
}

func TestNativeCodexReadCloseJoinsHandlersBeforeScratchReleaseAndRefusesLateRead(t *testing.T) {
	f := newNativeCodexReadFixture(t)
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	var handling context.Context
	f.source.verifier.hook = func(ctx context.Context) error {
		once.Do(func() { handling = ctx; close(entered); <-release })
		return nil
	}
	readDone := nativeReadLate(f)
	nativeReadAwait(t, entered)
	closeDone := make(chan error, 1)
	go func() { closeDone <- f.run.Close() }()
	nativeReadAwait(t, handling.Done())
	out, err := f.run.ReadSelectedCodex(context.Background(), thread.Request{})
	nativeReadCode(t, out, err, "TASK_UNAVAILABLE")
	select {
	case err := <-closeDone:
		t.Fatal("cleanup completed with an original handler running", err)
	default:
	}
	if retained := nativeReadRetention(f.scratch); retained.Released {
		t.Fatal("scratch released before handler drain", retained)
	}
	close(release)
	late := <-readDone
	nativeReadCode(t, late.out, late.err, "TASK_UNAVAILABLE")
	if err := <-closeDone; err != nil {
		t.Fatal("joined cleanup failed", err)
	}
	if err := f.run.Close(); err != nil || f.source.publication.f.closed.Load() != 1 || !nativeReadRetention(f.scratch).Released {
		t.Fatal("cleanup repeated or failed to release original pins", err)
	}
}

type nativeReadLateProcess struct {
	closes, waits atomic.Int32
	waited        chan struct{}
}

func (*nativeReadLateProcess) Read([]byte) (int, error)  { return 0, io.ErrClosedPipe }
func (*nativeReadLateProcess) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }
func (p *nativeReadLateProcess) Close() error            { p.closes.Add(1); return nil }
func (p *nativeReadLateProcess) Wait(context.Context) error {
	p.waits.Add(1)
	close(p.waited)
	return nil
}

type nativeReadLateBoundary struct {
	pipe             *taskIngressTestPipe
	started, release chan struct{}
	process          *nativeReadLateProcess
}

func (b *nativeReadLateBoundary) Verify(ctx context.Context, s codexclient.Selection) error {
	return b.pipe.Verify(ctx, s)
}
func (b *nativeReadLateBoundary) Launch(context.Context, codexclient.Selection) (codexclient.Process, error) {
	close(b.started)
	<-b.release
	return b.process, nil
}

func TestNativeCodexReadFirstCleanupBudgetNeverRearmsAfterLateKnownExit(t *testing.T) {
	f := newNativeCodexReadFixture(t)
	b := &nativeReadLateBoundary{pipe: f.source.publication.f.task.pipe, started: make(chan struct{}), release: make(chan struct{}), process: &nativeReadLateProcess{waited: make(chan struct{})}}
	var release sync.Once
	t.Cleanup(func() { release.Do(func() { close(b.release) }) })
	f.source.publication.f.profile.clients.New = func(selected codexclient.ProfileSelection, grant func(context.Context, task.Binding) error, dispatch func(context.Context, task.Intent) error) (*codexclient.Client, error) {
		s := selected.Selection
		f.source.factories.Add(1)
		client, err := codexclient.New(codexclient.Options{Selection: s, Followup: selected.Followup, Interrupt: selected.Interrupt, Boundary: b, Now: f.source.input.Now, Recheck: grant, RecheckDispatch: dispatch})
		f.source.client = client
		return client, err
	}
	readDone := nativeReadLate(f)
	nativeReadAwait(t, b.started)
	started := time.Now()
	if err := f.close(); !errors.Is(err, task.ErrUnknown) {
		t.Fatal("missing original registration/exit proof became known cleanup", err)
	}
	if time.Since(started) > nativeReadBudget+time.Second {
		t.Fatal("first bounded cleanup exceeded its budget")
	}
	release.Do(func() { close(b.release) })
	late := <-readDone
	nativeReadCode(t, late.out, late.err, "TASK_UNAVAILABLE")
	nativeReadAwait(t, f.directory.released)
	if err := f.close(); !errors.Is(err, task.ErrUnknown) {
		t.Fatal("late known exit erased the original unknown outcome", err)
	}
	if deadline, ok := f.directory.budget.Deadline(); !ok || deadline.After(started.Add(nativeReadBudget+time.Second)) || f.opens.Load() != 1 || f.source.factories.Load() != 1 {
		t.Fatal("cleanup renewed its deadline or original")
	}
	// Observe the ORIGINAL CPU Wait completion, without reissuing cleanup.
	nativeReadAwait(t, b.process.waited)
	if err := f.source.client.Close(context.Background()); !errors.Is(err, task.ErrUnknown) {
		t.Fatal("original client lost sticky unknown", err)
	}
	if b.process.closes.Load() != 1 || b.process.waits.Load() != 1 || nativeReadRetention(f.scratch).Released {
		t.Fatal("original late proxy was signalled twice or scratch released without proof", b.process.closes.Load(), b.process.waits.Load())
	}
}

func TestNativeCodexReadRefusedACKDoesNotCloseActiveRead(t *testing.T) {
	for _, reason := range []string{"before-prepare", "stale-handoff", "zero-digest", "crossed-digest"} {
		t.Run(reason, func(t *testing.T) {
			f := newNativeCodexReadFixture(t)
			if out, err := f.run.ReadSelectedCodex(context.Background(), thread.Request{}); out == nil || err != nil {
				t.Fatal("CPU original reader did not become active", out, err)
			}
			// The retirement that is asked releases f's active reader.
			asked, store, publication := nativeReadPublished(t)
			if reason == "before-prepare" {
				asked = newNativeCodexReadFixture(t)
				_, store = nativeReadEmptyRetirement(t, asked)
			}
			asked.run.codexRead = f.run.codexRead
			published := store.publishes
			input := wire.CoreRetirementACK{HandoffId: publication.HandoffId, ReceiptDigest: publication.ReceiptDigest}
			switch reason {
			case "stale-handoff":
				input.HandoffId = "handoff-stale"
			case "zero-digest":
				input.ReceiptDigest = hex.EncodeToString(make([]byte, 32))
			case "crossed-digest":
				digest := [32]byte{2}
				input.ReceiptDigest = hex.EncodeToString(digest[:])
			}
			outcome := retirementCall(t, asked.run, "core.retirement.ack", input)
			if outcome.Status != "refused" || outcome.Code != string(chathandoff.Refused) || store.publishes != published {
				t.Fatal("unselected ACK was not refused", outcome)
			}
			if nativeReadRetention(f.scratch).Released {
				t.Fatal("refused ACK closed the unrelated active T0 owner")
			}
			if out, err := f.run.ReadSelectedCodex(context.Background(), thread.Request{IncludeResult: true}); out == nil || err != nil || out.Text != "retained turn-1" {
				t.Fatal("refused ACK disabled the original reader", out, err)
			}
			if f.opens.Load() != 1 || f.source.factories.Load() != 1 {
				t.Fatal("refused ACK replaced the original")
			}
		})
	}
}

// These memory ports supply labelled CPU persistence for a real empty Chat
// lifecycle and handoff service. They establish no native journal/host proof.
type nativeReadRetirementJournal struct {
	chatComputerJournal
	root        journal.Root
	retireCalls int
}

func (j *nativeReadRetirementJournal) OpenFresh(_ context.Context, scope journal.Scope) (*repo.JournalHead, error) {
	return &repo.JournalHead{Scope: scope, Root: j.root}, nil
}

func (j *nativeReadRetirementJournal) Retire(_ context.Context, write journal.RetirementWrite) (*journal.RetirementReceipt, error) {
	j.retireCalls++
	return &journal.RetirementReceipt{Write: journal.CopyRetirement(write), PublicationDigest: [32]byte{1}}, nil
}

type nativeReadHandoffStore struct {
	guard     sync.Mutex
	head      repo.HandoffHead
	publishes int
}

func (s *nativeReadHandoffStore) Guard() owner.Gate           { return &s.guard }
func (s *nativeReadHandoffStore) Fence(context.Context) error { return nil }
func (s *nativeReadHandoffStore) Digest(record handoff.Record) ([32]byte, error) {
	if err := chathandoff.ValidateRecord(record); err != nil {
		return [32]byte{}, err
	}
	raw, err := json.Marshal(record)
	return sha256.Sum256(raw), err
}
func (s *nativeReadHandoffStore) Load(context.Context) (*repo.HandoffHead, error) {
	if s.head.Record == nil {
		return &repo.HandoffHead{}, nil
	}
	record := handoff.CopyRecord(*s.head.Record)
	return &repo.HandoffHead{Record: &record, Digest: s.head.Digest, EmptyRetirementChain: s.head.EmptyRetirementChain}, nil
}
func (s *nativeReadHandoffStore) Publish(ctx context.Context, expected [32]byte, record handoff.Record) (*repo.HandoffHead, error) {
	if ctx.Err() != nil || expected != s.head.Digest {
		return nil, chathandoff.Refused
	}
	if err := chathandoff.ValidateTransition(s.head.Record, expected, record); err != nil {
		return nil, err
	}
	digest, err := s.Digest(record)
	if err != nil {
		return nil, err
	}
	copy := handoff.CopyRecord(record)
	emptyChain := (s.head.Record == nil || s.head.EmptyRetirementChain) && len(record.Receipt.Write.Turns) == 0
	s.head = repo.HandoffHead{Record: &copy, Digest: digest, EmptyRetirementChain: emptyChain}
	s.publishes++
	return s.Load(ctx)
}

// Prepare is never reached: these fixtures record no terminal.
func (s *nativeReadHandoffStore) Prepare(context.Context, [32]byte, handoff.Record) (repo.HandoffPreparation, error) {
	return nil, chathandoff.Refused
}

func nativeReadEmptyRetirement(t *testing.T, f *nativeCodexReadFixture) (*nativeReadRetirementJournal, *nativeReadHandoffStore) {
	t.Helper()
	ctx := context.Background()
	peer := f.source.publication.ingress.peer
	scope := journal.Scope{ProfileID: peer.ProfileId, BackendGeneration: peer.BackendGeneration}
	root := journal.Root{Device: 1, Inode: 3, OwnerUID: 501}
	journal := &nativeReadRetirementJournal{root: root}
	physical, err := browser.New(ctx, browser.Scope{ProfileID: scope.ProfileID, BackendGeneration: scope.BackendGeneration}, &chatComputerPhysical{}, chatComputerClock{})
	if err != nil {
		t.Fatal(err)
	}
	retained, err := result.NewMemory(ctx, scope, result.TextLimits())
	if err != nil {
		t.Fatal(err)
	}
	f.run.chat, err = chatlifecycle.New(ctx, scope, chatlifecycle.Dependencies{Gate: gate.New(), Journal: journal, Browser: physical, Results: retained, ResultBytesLimit: chatlifecycle.OutputBytesLimit, IntentDigests: intent.SHA256{}, Codec: chatcodec.Lifecycle{}})
	if err != nil {
		t.Fatal(err)
	}
	f.run.browser, err = browserdesktop.New(ctx, peer)
	if err != nil {
		t.Fatal(err)
	}
	store := &nativeReadHandoffStore{}
	service, err := chathandoff.New(store)
	if err != nil {
		t.Fatal(err)
	}
	f.run.ingress = f.source.publication.ingress
	f.run.retirement = (&chatArea{freeze: f.run.freezeForRetirement, release: f.run.closeCodexRead, handoffs: service, binding: nativeReadBinding(f)}).retirement()
	return journal, store
}

// nativeReadBinding is the binding of the CPU handoff of f's backend.
func nativeReadBinding(f *nativeCodexReadFixture) handoff.Binding {
	peer := f.source.publication.ingress.peer
	return handoff.Binding{ProfileID: peer.ProfileId, BackendGeneration: peer.BackendGeneration, BuildID: "cpu-build", HostLifetimeID: "cpu-host", ChildLaunchID: "cpu-child", ParentRoot: journal.Root{Device: 1, Inode: 2, OwnerUID: 501}, ChatRoot: journal.Root{Device: 1, Inode: 3, OwnerUID: 501}}
}

// nativeReadPublished is a backend that has published its retirement over a
// reader of its own, with what it published.
func nativeReadPublished(t *testing.T) (*nativeCodexReadFixture, *nativeReadHandoffStore, wire.CoreRetirementPrepared) {
	t.Helper()
	f := newNativeCodexReadFixture(t)
	_, store := nativeReadEmptyRetirement(t, f)
	prepared := retirementCall(t, f.run, "core.retirement.prepare", wire.CoreRetirementPrepare{HandoffId: "handoff-exact"})
	var publication wire.CoreRetirementPrepared
	if prepared.Status != "ok" || json.Unmarshal(prepared.Data, &publication) != nil {
		t.Fatal("CPU retirement not published", prepared)
	}
	return f, store, publication
}

func TestNativeCodexReadKnownPreClientRefusalAllowsQuitAndRetirement(t *testing.T) {
	for _, finish := range []string{"quit", "retirement"} {
		t.Run(finish, func(t *testing.T) {
			f := newNativeCodexReadFixture(t)
			p := f.source.publication
			p.ingress.guard.mu.Lock()
			p.ingress.mu.Lock()
			p.ingress.task().Read = nil
			p.ingress.mu.Unlock()
			p.ingress.guard.mu.Unlock()
			out, err := f.run.ReadSelectedCodex(context.Background(), thread.Request{})
			nativeReadCode(t, out, err, "TASK_UNAVAILABLE")
			if f.profiles.profile != p.f.profile || p.f.profile.retained().Read != nil || len(p.f.profile.ownedClients()) != 0 || f.source.factories.Load() != 0 || !nativeReadRetention(f.scratch).Qualified {
				t.Fatal("fixture did not prove successful opening with a pre-client metadata refusal")
			}
			// Restoration does not retry initialization or give this failed owner a reader.
			if err := publishTaskReadMetadata(t, p, &p.metadata, &wire.TaskCodexReadSelection{ThreadId: "thread-exact", TurnId: "turn-1"}); err != nil {
				t.Fatal(err)
			}
			out, err = f.run.ReadSelectedCodex(context.Background(), thread.Request{})
			nativeReadCode(t, out, err, "TASK_UNAVAILABLE")
			if finish == "quit" {
				if err := f.run.Close(); err != nil {
					t.Fatal("known pre-client refusal poisoned normal Quit", err)
				}
			} else {
				journal, store := nativeReadEmptyRetirement(t, f)
				prepared := retirementCall(t, f.run, "core.retirement.prepare", wire.CoreRetirementPrepare{HandoffId: "cpu-handoff"})
				if prepared.Status != "ok" {
					t.Fatal("known pre-client refusal poisoned retirement prepare", prepared)
				}
				var publication wire.CoreRetirementPrepared
				if err := json.Unmarshal(prepared.Data, &publication); err != nil {
					t.Fatal(err)
				}
				ack := retirementCall(t, f.run, "core.retirement.ack", wire.CoreRetirementACK{HandoffId: publication.HandoffId, ReceiptDigest: publication.ReceiptDigest})
				if ack.Status != "ok" || journal.retireCalls != 1 || store.publishes != 2 {
					t.Fatal("known pre-client refusal poisoned retirement ACK", ack)
				}
			}
			if f.opens.Load() != 1 || f.source.factories.Load() != 0 || !nativeReadRetention(f.scratch).Released || p.f.closed.Load() != 1 {
				t.Fatal("cleanup erased sticky selection failure, replaced a resource or lacked known release")
			}
		})
	}
}

func TestNativeCodexReadKnownRefusalNeverErasesOpeningClaimOrReleaseFailure(t *testing.T) {
	for _, boundary := range []string{"opening", "claimed-client", "physical-release"} {
		t.Run(boundary, func(t *testing.T) {
			f := newNativeCodexReadFixture(t)
			profile := f.source.publication.f.profile
			switch boundary {
			case "opening":
				f.profiles.open = func() (*TaskProfile, error) {
					f.opens.Add(1)
					return profile, task.ErrUnavailable
				}
			case "claimed-client":
				factory := profile.clients.New
				profile.clients.New = func(selected codexclient.ProfileSelection, grant func(context.Context, task.Binding) error, dispatch func(context.Context, task.Intent) error) (*codexclient.Client, error) {
					client, err := factory(selected, grant, dispatch)
					if err != nil {
						return client, err
					}
					return client, task.ErrUnavailable
				}
			case "physical-release":
				p := f.source.publication.ingress
				p.guard.mu.Lock()
				p.mu.Lock()
				p.task().Read = nil
				p.mu.Unlock()
				p.guard.mu.Unlock()
				f.dirs.closeErrors[3] = true
			}
			out, err := f.run.ReadSelectedCodex(context.Background(), thread.Request{})
			nativeReadCode(t, out, err, "TASK_UNAVAILABLE")
			closeErr := f.close()
			if boundary == "physical-release" {
				if !errors.Is(closeErr, scratch.CloseUnknown) || nativeReadRetention(f.scratch).Released {
					t.Fatal("known pre-client refusal erased physical release uncertainty", closeErr)
				}
			} else if !errors.Is(closeErr, task.ErrUnavailable) {
				t.Fatal("opening or claimed-client failure was misclassified as a proved pre-client refusal", closeErr)
			}
			if f.opens.Load() != 1 || f.source.publication.f.closed.Load() != 1 {
				t.Fatal("cleanup replaced or lost the original owner")
			}
		})
	}
}

func TestNativeCodexReadOpeningOutlastingBudgetIsRetainedAndClosed(t *testing.T) {
	f := newNativeCodexReadFixture(t)
	entered, release := make(chan struct{}), make(chan struct{})
	var released sync.Once
	t.Cleanup(func() { released.Do(func() { close(release) }) })
	f.profiles.open = func() (*TaskProfile, error) {
		f.opens.Add(1)
		close(entered)
		<-release
		return f.source.publication.f.profile, nil
	}
	readDone := make(chan error, 1)
	go func() {
		_, err := f.run.ReadSelectedCodex(context.Background(), thread.Request{})
		readDone <- err
	}()
	nativeReadAwait(t, entered)
	if err := f.close(); !errors.Is(err, task.ErrUnknown) {
		t.Fatal("unjoined original opening became known cleanup", err)
	}
	if f.source.publication.f.closed.Load() != 0 {
		t.Fatal("profile closed before the original opening returned it")
	}
	released.Do(func() { close(release) })
	if err := <-readDone; err == nil {
		t.Fatal("late original opening disclosed data")
	}
	nativeReadAwait(t, f.directory.released)
	if f.source.publication.f.closed.Load() != 1 || f.source.factories.Load() != 0 {
		t.Fatal("late original opening was not retained and closed")
	}
	if err := f.close(); !errors.Is(err, task.ErrUnknown) {
		t.Fatal("late completion erased the original unknown outcome", err)
	}
}

func TestNativeCodexReadScratchOpeningFailureIsStickyUnknown(t *testing.T) {
	f := newNativeCodexReadFixture(t)
	f.dirs.childName = "../elsewhere"
	for i := 0; i < 2; i++ {
		out, err := f.run.ReadSelectedCodex(context.Background(), thread.Request{})
		nativeReadCode(t, out, err, "TASK_OBSERVATION_UNKNOWN")
	}
	if err := f.close(); !errors.Is(err, scratch.Invalid) || errors.Is(err, task.ErrUnknown) {
		t.Fatal("scratch refusal was lost or reclassified", err)
	}
	if f.opens.Load() != 1 || f.source.factories.Load() != 0 || f.source.publication.f.closed.Load() != 1 {
		t.Fatal("failed scratch opening was retried or lost the profile")
	}
}

// Unattempted states that no provider client was ever attempted, so a client the
// lifetime already owns refutes it even while the read slot is unclaimed.
func TestNativeCodexReadRefusalOverAnOwnedClientIsNotUnattempted(t *testing.T) {
	p := newTaskPublicationFixture(t)
	profiles := newCodexReadProfiles(PublishedCodexReadSource{Current: p.ingress, HostID: p.input.HostID, Verifier: &taskReadVerifier{pipe: p.f.task.pipe}, Now: time.Now},
		func() (*TaskProfile, error) { return p.f.profile, nil })
	if _, err := profiles.OpenSelected(context.Background()); err != nil {
		t.Fatal(err)
	}
	refused := func() capability.SelectedSelection {
		t.Helper()
		out, err := profiles.Select(context.Background(), storeport.SelectedScratch{Path: p.input.ScratchRoot, Device: 7, Inode: 4})
		if err != task.ErrUnavailable {
			t.Fatal("read of an unpublished selection was not unavailable", err)
		}
		return out
	}
	if !refused().Unattempted {
		t.Fatal("refusal before any client was not unattempted")
	}
	p.f.selectTurn(t, 1)
	if refused().Unattempted {
		t.Fatal("refusal over an owned client claimed nothing was attempted")
	}
}

// A withdrawn runtime refuses before its retained read is asked, so nothing is
// opened for it even while the read service itself is still open.
func TestNativeCodexReadWithdrawnRuntimeRefusesBeforeItsRead(t *testing.T) {
	f := newNativeCodexReadFixture(t)
	// A close with no steps only marks the runtime; the read service stays open.
	if err := f.run.lifetime.Close(); err != nil {
		t.Fatal(err)
	}
	out, err := f.run.ReadSelectedCodex(context.Background(), thread.Request{})
	nativeReadCode(t, out, err, "TASK_UNAVAILABLE")
	var absent *nativeRuntime
	out, err = absent.ReadSelectedCodex(context.Background(), thread.Request{})
	nativeReadCode(t, out, err, "TASK_UNAVAILABLE")
	if f.opens.Load() != 0 || f.source.factories.Load() != 0 || len(f.dirs.calls) != 0 {
		t.Fatal("withdrawn runtime reached its read")
	}
}
