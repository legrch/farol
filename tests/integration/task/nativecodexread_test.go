package task_test

// CPU composition only: existing memory journal, publication, net.Pipe Client
// and scratch descriptor double. No OpenTaskProfile, native filesystem, provider,
// app, profile, build or live execution is performed by these tests.
import (
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/boot/container"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	storeport "github.com/legrch/farol/apps/engine/modules/task/app/ports/store"
	profilesvc "github.com/legrch/farol/apps/engine/modules/task/app/services/profile"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/apps/engine/modules/task/inbound/peers/thread"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
	"github.com/legrch/farol/apps/engine/modules/task/infra/scratch"
	"github.com/legrch/farol/pkg/profile"
	"github.com/legrch/farol/tests/support/taskfixture"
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

// codexReadProfiles is the composed selected-read source with its opening
// scripted and the lifetime it opened observed.
type codexReadProfiles struct {
	*profilesvc.Reads
	open    func() (*TaskProfile, error)
	profile *TaskProfile
}

func newCodexReadProfiles(input PublishedCodexReadSource, open func() (*TaskProfile, error)) *codexReadProfiles {
	p := &codexReadProfiles{open: open}
	p.Reads = container.NewTaskReads(input.Current.contract(), input.read(), func() (*container.TaskProfile, error) {
		opened, err := p.open()
		p.profile = opened
		return opened.product(), err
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
	run       *codexReads
	opens     atomic.Int32
}

func (f *nativeCodexReadFixture) close() error { return f.run.closeCodexRead() }

func newNativeCodexReadFixture(t *testing.T) *nativeCodexReadFixture {
	t.Helper()
	f := &nativeCodexReadFixture{source: newTaskReadSourceFixture(t), dirs: newTaskScratchDouble()}
	input := f.source.input
	input.HostID = "codex"
	// Script only the trusted launcher mapping and CPU scratch physical spelling.
	f.source.publication.f.task.Pipe.Selection.Binding.HostID = input.HostID
	f.source.publication.f.task.Pipe.Selection.ScratchRoot = "/app/tmp/" + f.dirs.childName
	f.scratch = scratch.NewWith("/app/tmp", f.dirs)
	f.directory = &nativeReadDirectory{SelectedDirectory: scratch.Selected{Resource: f.scratch}, released: make(chan struct{})}
	f.profiles = newCodexReadProfiles(input, func() (*TaskProfile, error) {
		f.opens.Add(1)
		return f.source.publication.f.profile, nil
	})
	f.opening = &nativeReadOpening{codexReadProfiles: f.profiles}
	f.run = &codexReads{read: container.NewCodexRead(context.Background(), f.directory, f.opening)}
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
	if err != nil || out == nil || out.Text != "" || f.profiles.profile != f.source.publication.f.profile || f.opens.Load() != 1 || f.source.factories.Load() != 1 || f.source.publication.f.task.Pipe.Launches.Load() != 1 {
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
					if phase == "after-io" && p.f.task.Pipe.Count("thread/items/list") == 0 {
						return nil
					}
					if changed.Swap(true) {
						return nil
					}
					if change == "withdrawal" {
						_, err := p.ingress.Deactivate(context.Background(), "native-read-withdraw")
						return err
					}
					mutateTaskReadPublication(p, func(a *codexclient.AuthoritySnapshot, ref *publication.Read) {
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
				if phase == "before-io" && p.f.task.Pipe.Launches.Load() != 0 || phase == "after-io" && p.f.task.Pipe.Count("thread/items/list") == 0 {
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

type nativeReadLateProcess struct {
	closes, waits atomic.Int32
	waited        chan struct{}
}

func (*nativeReadLateProcess) Read([]byte) (int, error) { return 0, io.ErrClosedPipe }

func (*nativeReadLateProcess) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func (p *nativeReadLateProcess) Close() error { p.closes.Add(1); return nil }

func (p *nativeReadLateProcess) Wait(context.Context) error {
	p.waits.Add(1)
	close(p.waited)
	return nil
}

type nativeReadLateBoundary struct {
	pipe             *taskfixture.TaskIngressTestPipe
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
	b := &nativeReadLateBoundary{pipe: f.source.publication.f.task.Pipe, started: make(chan struct{}), release: make(chan struct{}), process: &nativeReadLateProcess{waited: make(chan struct{})}}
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

// Unattempted speaks of the read's own client. One that a handed off task holds is
// not it: the lifetime ends it and reports its failure whatever the read answers.
func TestNativeCodexReadRefusalBesideATurnClientIsUnattempted(t *testing.T) {
	p := newTaskPublicationFixture(t)
	profiles := newCodexReadProfiles(PublishedCodexReadSource{Current: p.ingress, HostID: p.input.HostID, Verifier: &taskReadVerifier{pipe: p.f.task.Pipe}, Now: time.Now},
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
	p.f.input.Selection, p.f.input.Followup.Selection = p.f.task.Pipe.Selection, p.f.task.Pipe.Selection
	if _, err := taskHandoffOver(t, p.f).send(t, context.Background(), task.Create, "create"); err != nil {
		t.Fatal(err)
	}
	if len(p.f.profile.ownedClients()) != 1 {
		t.Fatal("the task holds no client of its own")
	}
	if !refused().Unattempted {
		t.Fatal("a turn's client was counted as the read's")
	}
}
