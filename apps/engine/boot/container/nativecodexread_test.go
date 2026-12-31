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
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	agentsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/agent"
	discoverapp "github.com/legrch/farol/apps/engine/modules/task/app/services/discover"
	modelapp "github.com/legrch/farol/apps/engine/modules/task/app/services/policy"
	codexdomain "github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/boot/bind"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	chathandoff "github.com/legrch/farol/apps/engine/modules/chat/app/services/handoff"
	chatlifecycle "github.com/legrch/farol/apps/engine/modules/chat/app/services/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/browser"
	chatcodec "github.com/legrch/farol/apps/engine/modules/chat/infra/codec"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/gate"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/intent"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/result"
	settingssvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/budget"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	storeport "github.com/legrch/farol/apps/engine/modules/task/app/ports/store"
	handoffsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	profilesvc "github.com/legrch/farol/apps/engine/modules/task/app/services/profile"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/selection"
	projectdomain "github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	sourcect "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/source"
	"github.com/legrch/farol/apps/engine/modules/task/inbound/peers/thread"
	selectionrpc "github.com/legrch/farol/apps/engine/modules/task/inbound/rpc/selection"
	tasklaunch "github.com/legrch/farol/apps/engine/modules/task/infra/launch"
	"github.com/legrch/farol/apps/engine/modules/task/infra/scratch"
	wire "github.com/legrch/farol/gen/desktop/v1"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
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

type NativeCodexReadSelection = tasklaunch.Read

// codexReadProfiles is the composed selected-read source with its opening
// scripted and the lifetime it opened observed.
type codexReadProfiles struct {
	*profilesvc.Reads
	open    func() (*TaskProfile, error)
	profile *TaskProfile
}

func newCodexReadProfiles(input PublishedCodexReadSource, open func() (*TaskProfile, error)) *codexReadProfiles {
	p := &codexReadProfiles{open: open}
	p.Reads = NewTaskReads(input.Current.published, input.read(), func() (*TaskProfile, error) {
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
	run       *container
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
	f.run = &container{computers: computerOwners{connector: &Connector{}}, tasks: taskOwners{codexRead: NewCodexRead(context.Background(), f.directory, f.opening)}}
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

func nativeReadRetention(s *scratch.Resource) scratch.Retention { return s.Retention() }

// A launch without the native pair selects no Codex read. Its start composes neither the read nor
// the handoff beside it: no method of either is served, no check of Codex is
// asked for, nothing measured travels, and its end has nothing to end.
func TestNativeLaunchWithoutACodexReadComposesNoHandoff(t *testing.T) {
	r := &container{computers: computerOwners{ingress: &ComputerIngress{}, settings: settingssvc.New(settingssvc.Dependencies{}), connector: &Connector{}}}
	tasks := &taskArea{lifetime: context.Background(), owned: r}
	NativeLaunch{}.CodexRead.Compose(func(read tasklaunch.Read) {
		t.Error("a launch without a selection composed one", read)
		tasks.compose(r, read)
	})
	if r.task().codexRead != nil || r.task().handoff != nil || r.computer().ingress.codexRead != nil || r.computer().ingress.handoff != nil {
		t.Fatal("composed without a selection")
	}
	if r.task().handoff.Owner() != nil {
		t.Fatal("host pipe")
	}
	used := func(context.Context) (time.Time, func(context.Context) error, error) {
		t.Error("a lease was asked for")
		return time.Time{}, nil, task.ErrUnavailable
	}
	sealed := r.computer().ingress.codexRead.Open(context.Background(), selection.SlotDependencies{Lease: used, WithDeadline: context.WithDeadline})
	methods, err := invocation.Open(bind.Selection(sealed))
	if err != nil {
		t.Fatal(err)
	}
	selected := selectionrpc.Selection(sealed)
	served := r.computer().ingress.handoff.Over(capability.HandoffSlot{Project: func(context.Context, projectdomain.AgentProject) (bool, error) { return false, task.ErrUnavailable }, Read: used, Write: used, Published: func(context.Context) error { return nil }, Stopped: envelope.StopOf})
	if len(methods) != 0 || selected != nil || served.Sees() || served.Controls() {
		t.Fatal("connector", methods, selected)
	}
	if (settingssvc.Measurements{Settings: r.computer().settings}).Last() != nil {
		t.Fatal("a measurement was invented")
	}
	if err := r.closeCodexRead(); err != nil {
		t.Fatal("the end of nothing", err)
	}
}

// The end of the read and of the handoff can each leave something, and neither
// hides the other.
func TestNativeCodexReadCloseTellsEveryFailure(t *testing.T) {
	f := newNativeCodexReadFixture(t)
	f.profiles.open = func() (*TaskProfile, error) { return f.source.publication.f.profile, task.ErrUnknown }
	out, err := f.run.ReadSelectedCodex(context.Background(), thread.Request{})
	nativeReadCode(t, out, err, "TASK_OBSERVATION_UNKNOWN")
	left := errors.New("the handoff left a call")
	f.run.task().handoff = handoffsvc.NewRun(handoffsvc.RunDependencies{Rights: handoffsvc.Rights{See: true}, Clock: systemclock.System{}, WithDeadline: context.WithDeadline,
		Grants: struct{ capability.HandoffGrants }{}, Budget: budget.New(time.Now, context.WithDeadline),
		Open:   func() (handoffsvc.Dependencies, error) { return handoffsvc.Dependencies{}, task.ErrUnavailable },
		Retire: func(context.Context, func(context.Context) bool) error { return left }})
	if err := f.close(); !errors.Is(err, left) || !errors.Is(err, task.ErrUnknown) {
		t.Fatal("a failure of the end was lost", err)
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
	f.run.chat().retirement = (&chatArea{freeze: f.run.freezeForRetirement, release: f.run.closeCodexRead}).retirement()
	prepared := retirementCall(t, f.run, "core.retirement.prepare", wire.CoreRetirementPrepare{HandoffId: "handoff-1"})
	if prepared.Status != "unknown" || prepared.Code != "NATIVE_RETIREMENT_UNKNOWN" {
		t.Fatal("unknown original cleanup reached Chat prepare", prepared)
	}
	// A publication that exists is not acknowledged over that same reader either.
	published, store, publication := nativeReadPublished(t)
	published.run.task().codexRead = f.run.task().codexRead
	ack := retirementCall(t, published.run, "core.retirement.ack", wire.CoreRetirementACK{HandoffId: publication.HandoffId, ReceiptDigest: publication.ReceiptDigest})
	if ack.Status != "unknown" || ack.Code != "NATIVE_RETIREMENT_UNKNOWN" || store.publishes != 1 {
		t.Fatal("unknown original cleanup reached Chat ACK", ack, store.publishes)
	}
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
			asked.run.task().codexRead = f.run.task().codexRead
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
	head      handoff.Head
	publishes int
}

// No case here reads history through the memory store.
func (*nativeReadHandoffStore) HistoryPage(context.Context, repo.HistoryAnchor, string, uint32) (*repo.HistoryPage, error) {
	return nil, chathandoff.Refused
}

func (*nativeReadHandoffStore) HistoryFind(context.Context, repo.HistoryAnchor, string, repo.HistoryKey) (*repo.HistoryMatch, error) {
	return nil, chathandoff.Refused
}

func (*nativeReadHandoffStore) HistoryTail(context.Context, repo.HistoryAnchor, string, string) (*repo.HistoryMatch, error) {
	return nil, chathandoff.Refused
}

func (s *nativeReadHandoffStore) Guard() owner.Gate { return &s.guard }

func (s *nativeReadHandoffStore) Fence(context.Context) error { return nil }

func (s *nativeReadHandoffStore) Digest(record handoff.Record) ([32]byte, error) {
	if err := record.Validate(); err != nil {
		return [32]byte{}, err
	}
	raw, err := json.Marshal(record)
	return sha256.Sum256(raw), err
}

func (s *nativeReadHandoffStore) Load(context.Context) (*handoff.Head, error) {
	if s.head.Record == nil {
		return &handoff.Head{}, nil
	}
	record := handoff.CopyRecord(*s.head.Record)
	return &handoff.Head{Record: &record, Digest: s.head.Digest, EmptyRetirementChain: s.head.EmptyRetirementChain}, nil
}

func (s *nativeReadHandoffStore) Publish(ctx context.Context, expected [32]byte, record handoff.Record) (*handoff.Head, error) {
	if ctx.Err() != nil || expected != s.head.Digest {
		return nil, chathandoff.Refused
	}
	if err := record.ValidateTransition(s.head.Record, expected); err != nil {
		return nil, err
	}
	digest, err := s.Digest(record)
	if err != nil {
		return nil, err
	}
	copy := handoff.CopyRecord(record)
	emptyChain := (s.head.Record == nil || s.head.EmptyRetirementChain) && len(record.Receipt.Write.Turns) == 0
	s.head = handoff.Head{Record: &copy, Digest: digest, EmptyRetirementChain: emptyChain}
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
	retained, err := result.NewMemory(ctx, root, scope, result.TextLimits())
	if err != nil {
		t.Fatal(err)
	}
	f.run.chat().lifecycle, err = chatlifecycle.New(ctx, scope, chatlifecycle.Dependencies{Gate: gate.New(), Journal: journal, Browser: physical, Results: retained, ResultBytesLimit: chatlifecycle.OutputBytesLimit, IntentDigests: intent.SHA256{}, Codec: chatcodec.Lifecycle{}})
	if err != nil {
		t.Fatal(err)
	}
	f.run.chat().browser, err = BrowserExchange(ctx, peer)
	if err != nil {
		t.Fatal(err)
	}
	store := &nativeReadHandoffStore{}
	service, err := chathandoff.New(store)
	if err != nil {
		t.Fatal(err)
	}
	f.run.computer().ingress = f.source.publication.ingress
	f.run.chat().retirement = (&chatArea{freeze: f.run.freezeForRetirement, release: f.run.closeCodexRead, handoffs: service, binding: nativeReadBinding(f)}).retirement()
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
			p.ingress.held.Fence.Lock()
			p.ingress.held.State.Lock()
			p.ingress.task().Read = nil
			p.ingress.held.State.Unlock()
			p.ingress.held.Fence.Unlock()
			out, err := f.run.ReadSelectedCodex(context.Background(), thread.Request{})
			nativeReadCode(t, out, err, "TASK_UNAVAILABLE")
			if f.profiles.profile != p.f.profile || p.f.profile.retained().Read != nil || len(p.f.profile.ownedClients()) != 0 || f.source.factories.Load() != 0 || !nativeReadRetention(f.scratch).Qualified {
				t.Fatal("fixture did not prove successful opening with a pre-client metadata refusal")
			}
			// Restoration does not retry initialization or give this failed owner a reader.
			if err := publishTaskReadMetadata(t, p, &p.metadata, &sourcect.ReadReference{ThreadID: "thread-exact", TurnID: "turn-1"}); err != nil {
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
	var absent *container
	out, err = absent.ReadSelectedCodex(context.Background(), thread.Request{})
	nativeReadCode(t, out, err, "TASK_UNAVAILABLE")
	if f.opens.Load() != 0 || f.source.factories.Load() != 0 || len(f.dirs.calls) != 0 {
		t.Fatal("withdrawn runtime reached its read")
	}
}

// Composing the handoff of a launch starts and writes nothing: the folders of
// Codex and of the agents' work stay empty until a read asks.
func TestComposingTheHandoffStartsNothing(t *testing.T) {
	home, directory, temporary := t.TempDir(), t.TempDir(), t.TempDir()
	tasks := &taskArea{lifetime: context.Background(), owned: &container{computers: computerOwners{ingress: &ComputerIngress{}}},
		home: home, directory: directory, read: tasklaunch.Read{HostID: "codex", TrustedTemp: temporary, Handoff: tasklaunch.HandoffRights{See: true, Create: true}}}
	if tasks.handoff(nil) == nil {
		t.Fatal("no handoff")
	}
	for _, folder := range []string{home, directory, temporary} {
		if entries, err := os.ReadDir(folder); err != nil || len(entries) != 0 {
			t.Fatal(folder, entries, err)
		}
	}
}

// preparing is an agent's publication and a search for Codex that lasts until it
// is given up. No port beside them is reached.
type preparing struct {
	clientport.CodexDaemon
	clientport.CodexConnections
	clientport.CodexFolders
	entered chan struct{}
}

func (preparing) Facts(context.Context) (projectdomain.AgentFacts, error) {
	return projectdomain.AgentFacts{Grant: projectdomain.Grant{FullShell: true, Generation: 1,
		Workspaces: []projectdomain.GrantWorkspace{{WorkspaceID: "work", Root: "/work", Access: "write"}}}}, nil
}
func (p preparing) Select(ctx context.Context, _ codexdomain.Expected) (codexdomain.Probed, error) {
	close(p.entered)
	<-ctx.Done()
	return codexdomain.Probed{}, ctx.Err()
}

func TestRetirementClosesAPreparationUnderWayBeforeTheLifetime(t *testing.T) {
	ports := preparing{entered: make(chan struct{})}
	agent, err := agentsvc.New(context.Background(), agentsvc.Dependencies{Publication: ports, Hosts: ports, Daemon: ports, Connections: ports, Folders: ports,
		Models: modelapp.AgentModels{Policy: modelPolicy()}, ProfileID: "profile", HostID: "codex", Home: "/fixture/.codex", WithTimeout: context.WithTimeout})
	if err != nil {
		t.Fatal(err)
	}
	prepared := make(chan error, 1)
	go func() {
		_, err := agent.Prepare(context.Background(), agentsvc.PrepareQuery{})
		prepared <- err
	}()
	<-ports.entered
	ended := false
	next := func(context.Context, func(context.Context) bool) error {
		ended = true
		if _, err := agent.Prepare(context.Background(), agentsvc.PrepareQuery{}); err != task.ErrUnavailable {
			t.Error("the lifetime ends beside an open agent service", err)
		}
		return nil
	}
	daemon := codexclient.NewDaemon("/fixture", "/fixture/work", nil)
	retire := retireAgents(func() (*agentsvc.Service, error) { return agent, nil }, daemon, codexDiscovery(nil), next)
	if err := retire(context.Background(), func(context.Context) bool { return true }); err != nil || !ended {
		t.Fatal(err, ended)
	}
	select {
	case err := <-prepared:
		if err != task.ErrUnavailable {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the preparation outlives retirement")
	}
}

// hangingListing answers no listing until it is let go.
type hangingListing struct {
	clientport.Executables
	entered, release chan struct{}
}

func (h hangingListing) Versions(string) []string {
	close(h.entered)
	<-h.release
	return nil
}

func TestRetirementBoundsTheDrainAndStillEndsTheLifetime(t *testing.T) {
	files := hangingListing{entered: make(chan struct{}), release: make(chan struct{})}
	discovery := discoverapp.New(discoverapp.Dependencies{Places: codexdomain.Places{Listings: []codexdomain.Listing{{Directory: "/versions"}}},
		Files: files, WithTimeout: context.WithTimeout})
	caller, leave := context.WithCancel(context.Background())
	searched := make(chan struct{})
	go func() {
		defer close(searched)
		_, _ = discovery.Discover(caller, discoverapp.DiscoverQuery{})
	}()
	<-files.entered
	leave()
	<-searched
	ran := 0
	next := func(ctx context.Context, _ func(context.Context) bool) error {
		ran++
		if ctx.Err() != nil {
			t.Error("the lifetime is ended under a context that ran out", ctx.Err())
		}
		return nil
	}
	refused := func() (*agentsvc.Service, error) { return nil, task.ErrUnavailable }
	retire := retireAgents(refused, codexclient.NewDaemon("/fixture", "/fixture/work", nil), discovery, next)
	began := time.Now()
	err := retire(context.Background(), func(context.Context) bool { return true })
	if !errors.Is(err, task.ErrUnknown) || ran != 1 || time.Since(began) < agentDrain || time.Since(began) > 2*agentDrain {
		t.Error(err, ran, time.Since(began))
	}
	close(files.release)
	if err := retire(context.Background(), func(context.Context) bool { return true }); err != nil || ran != 2 {
		t.Error(err, ran)
	}
}
