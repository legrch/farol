package container

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/boot/bind"
	chathandoff "github.com/legrch/farol/apps/engine/modules/chat/app/services/handoff"
	computercapability "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	computerclient "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	computerrepo "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	settingssvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/budget"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	storeport "github.com/legrch/farol/apps/engine/modules/task/app/ports/store"
	agentsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/agent"
	discoverapp "github.com/legrch/farol/apps/engine/modules/task/app/services/discover"
	handoffsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	modelapp "github.com/legrch/farol/apps/engine/modules/task/app/services/policy"
	profilesvc "github.com/legrch/farol/apps/engine/modules/task/app/services/profile"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/selection"
	codexdomain "github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	projectdomain "github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	sourcect "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/source"
	"github.com/legrch/farol/apps/engine/modules/task/inbound/peers/thread"
	selectionrpc "github.com/legrch/farol/apps/engine/modules/task/inbound/rpc/selection"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
	tasklaunch "github.com/legrch/farol/apps/engine/modules/task/infra/launch"
	"github.com/legrch/farol/apps/engine/modules/task/infra/scratch"
	wire "github.com/legrch/farol/gen/desktop/v1"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/farol/pkg/ipc"
	desktoplifetime "github.com/legrch/farol/pkg/lifetime"
	"github.com/legrch/farol/pkg/profile"
	desktopserver "github.com/legrch/farol/pkg/server"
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
			if f.profiles.profile != p.f.profile || !p.f.profile.unclaimed() || f.source.factories.Load() != 0 || !nativeReadRetention(f.scratch).Qualified {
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

// selectedCodexReadMethod is the wire name of the one selected read.
const selectedCodexReadMethod = "task.codex.selected.read"

type readConnectorJournal struct{ *taskPublicationStore }

func (j readConnectorJournal) WithOwnerApproval(_ context.Context, inspect func(accessrepo.Status, *authority.Approval) error) error {
	a := j.approval.Clone()
	return inspect(accessrepo.Status{Revision: j.revision, Generation: a.Generation, ApprovalPresent: true}, &a)
}

func (j readConnectorJournal) PublishConnector(ctx context.Context, in computerrepo.ConnectorLaunch) (computerrepo.ConnectorPublication, error) {
	p, err := j.Admit(ctx, j.revision, in.Admission, in.Participant)
	if err != nil {
		return computerrepo.ConnectorPublication{}, err
	}
	return computerrepo.ConnectorPublication{Revision: j.revision, OriginalPublished: true, Participant: p.Clone(), Approval: j.approval.Clone()}, nil
}

func (readConnectorJournal) ResumeConnector(context.Context, computerrepo.ConnectorLaunch) (computerrepo.ConnectorPublication, error) {
	return computerrepo.ConnectorPublication{}, errors.New("unexpected resume")
}

func (readConnectorJournal) WithdrawConnectorForStop(context.Context, string, string) error {
	return errors.New("unexpected original stop")
}

func (j readConnectorJournal) WithdrawConnector(_ context.Context, id string) error {
	j.RevokeParticipant(id)
	return nil
}

// selectedReadConnectorWith opens one admitted connector after configure has set
// its optional read source.
func selectedReadConnectorWith(t *testing.T, configure func(*computerConnector, *taskReadSourceFixture)) (*computerConnector, *taskReadSourceFixture, *connectorEndpointFixture, *wire.ComputerConnectorOpened) {
	t.Helper()
	f := newTaskReadSourceFixture(t)
	p := f.publication
	p.ingress.store = readConnectorJournal{p.store}
	f.input.HostID, p.f.task.Pipe.Selection.Binding.HostID = "codex", "codex"
	endpoint := &connectorEndpointFixture{}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	s, err := composeConnector(ctx, p.ingress, readConnectorJournal{p.store}, p.store.clock, func(_ context.Context, binding wire.ComputerConnectorBinding, methods map[string]envelope.Method) (connectorEndpoint, error) {
		endpoint.value = wire.ComputerConnectorEndpoint{Binding: binding, SocketPath: "/fixture/connector.sock", Token: strings.Repeat("a", 64)}
		endpoint.methods = methods
		return endpoint, nil
	}, nil, readConnectorJournal{p.store})
	if err != nil {
		t.Fatal(err)
	}
	configure(s, f)
	in := wire.ComputerConnectorOpen{Publication: p.ingress.receipt(), RuntimeId: "runtime", ConnectorGeneration: "1", LaunchDigest: strings.Repeat("b", 64)}
	opened, err := s.Open(ctx, "connector-open", in)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Shutdown(); err != nil {
			t.Error(err)
		}
	})
	return s, f, endpoint, opened
}

func selectedReadTransport(t *testing.T, endpoint *connectorEndpointFixture) func(string, json.RawMessage) wire.Outcome {
	t.Helper()
	server, err := desktopserver.New(desktopserver.Config{BuildID: BuildID, ProfileID: endpoint.value.Binding.ProfileId, Generation: endpoint.value.Binding.BackendGeneration, Methods: endpoint.methods})
	if err != nil {
		t.Fatal(err)
	}
	host, backend := net.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- server.Serve(ctx, backend, backend) }()
	t.Cleanup(func() { cancel(); _ = host.Close(); <-done })
	sequence := 0
	call := func(method string, body json.RawMessage) wire.Outcome {
		sequence++
		in := wire.Request{Jsonrpc: "2.0", Id: taskfixture.WireTestID(sequence), Method: method}
		in.Params.Body = body
		if method != "core.handshake" {
			in.Params.Context = &wire.Context{ProfileId: endpoint.value.Binding.ProfileId, BackendGeneration: endpoint.value.Binding.BackendGeneration}
		}
		data, err := json.Marshal(in)
		if err != nil || ipc.WriteFrame(host, data) != nil {
			t.Fatal("transport request failed", err)
		}
		raw, err := ipc.ReadFrame(host)
		var response wire.Response
		if err != nil || json.Unmarshal(raw, &response) != nil || response.Result == nil {
			t.Fatal("transport response failed", string(raw), err)
		}
		return *response.Result
	}
	hello, _ := json.Marshal(wire.Handshake{ProtocolMajor: wire.ProtocolMajor, ProtocolMinor: wire.ProtocolMinor, BuildId: BuildID, ProfileId: endpoint.value.Binding.ProfileId})
	identity := call("core.handshake", hello)
	var value wire.Identity
	if identity.Status != "ok" || json.Unmarshal(identity.Data, &value) != nil || slices.Contains(value.Capabilities, selectedCodexReadMethod) != (endpoint.methods[selectedCodexReadMethod].Handle != nil) {
		t.Fatal("crossed read capability")
	}
	return call
}

// The handoff is off unless the launch turned it on, and never reaches the host
// pipe. Sight alone registers only reads; control adds the changes. Registering
// opens nothing.
func TestTaskHandoffIsRegisteredOnlyWhereTheLaunchTurnedItOn(t *testing.T) {
	reads := []string{"task.handoff.catalogue", "task.handoff.list", "task.handoff.operation", "task.handoff.result", "task.handoff.status"}
	for name, c := range map[string]struct {
		rights tasklaunch.HandoffRights
		want   []string
	}{
		"off":           {},
		"create alone":  {rights: tasklaunch.HandoffRights{Create: true}},
		"start":         {tasklaunch.HandoffRights{See: true, Create: true}, slices.Sorted(slices.Values(append([]string{"task.handoff.create"}, reads...)))},
		"control alone": {rights: tasklaunch.HandoffRights{Control: true}},
		"see":           {tasklaunch.HandoffRights{See: true}, reads},
		"control":       {tasklaunch.HandoffRights{See: true, Control: true}, slices.Sorted(slices.Values(append([]string{"task.handoff.create", "task.handoff.message", "task.handoff.continue", "task.handoff.stop"}, reads...)))},
	} {
		t.Run(name, func(t *testing.T) {
			s, _, endpoint, opened := selectedReadConnectorWith(t, func(s *computerConnector, _ *taskReadSourceFixture) {
				tasks := &taskArea{lifetime: context.Background(), owned: &container{computers: computerOwners{ingress: s.root}},
					read: tasklaunch.Read{HostID: "codex", TrustedTemp: t.TempDir(), Handoff: c.rights}}
				s.root.handoff = tasks.handoff(nil)
			})
			handoff := func(methods map[string]envelope.Method) (named []string) {
				for _, method := range slices.Sorted(maps.Keys(methods)) {
					if strings.HasPrefix(method, "task.handoff.") {
						named = append(named, method)
					}
				}
				return named
			}
			if got := handoff(endpoint.methods); !slices.Equal(got, c.want) || opened.CodexRead != nil {
				t.Fatal("connector", got)
			}
			if got := append(handoff(s.Methods()), handoff(s.root.Methods())...); len(got) != 0 {
				t.Fatal("host pipe", got)
			}
			if len(c.want) == 0 {
				out := selectedReadTransport(t, endpoint)("task.handoff.list", json.RawMessage(`{}`))
				if out.Status != "unavailable" || out.Code == nil || *out.Code != "capability_unavailable" {
					t.Fatal("a call without the switch", out)
				}
			}
		})
	}
}

// The owner lists and stops on the host pipe whatever the launch granted the
// connector, the connector has neither method, and the end of the run ends what
// only the owner opened.
func TestTaskOwnerMethodsNeedNoRightOfTheConnector(t *testing.T) {
	for name, rights := range map[string]tasklaunch.HandoffRights{"off": {}, "see": {See: true}, "control": {See: true, Control: true}} {
		t.Run(name, func(t *testing.T) {
			h := composeHandoff(t, func(h *handoffRun) { h.rights = &rights })
			methods, err := invocation.Open(bind.HandoffOwner(h.run.task().handoff.Owner()))
			if err != nil {
				t.Fatal(err)
			}
			if names := slices.Sorted(maps.Keys(methods)); !slices.Equal(names, []string{"task.owner.list", "task.owner.release", "task.owner.stop"}) {
				t.Fatal("host pipe", names)
			}
			for method := range h.endpoint.methods {
				if strings.HasPrefix(method, "task.owner.") {
					t.Fatal("the connector serves", method)
				}
			}
			call := func(method, operation string, body any) *envelope.Outcome {
				raw, err := json.Marshal(body)
				if err != nil {
					t.Fatal(err)
				}
				out, err := methods[method].Handle(context.Background(), envelope.Request{OperationID: operation, Body: raw})
				if err != nil {
					t.Fatal(err)
				}
				return out
			}
			if out := call("task.owner.list", "", struct{}{}); out.Status != "ok" || string(out.Data) != `{"rows":[]}` || h.openings.Load() != 1 {
				t.Fatal("list", out.Status, out.Code, h.openings.Load())
			}
			press := wire.TaskHandoffStop{TaskId: "t-000000000000000000000000", DispatchId: "dispatch", DeadlineMillis: fmt.Sprint(time.Now().Add(15 * time.Second).UnixMilli())}
			if out := call("task.owner.stop", "press", press); out.Status != "refused" || out.Code != task.ErrNotFound.Error() {
				t.Fatal("stop", out.Status, out.Code)
			}
			if err := ended(t, h.closing()); err != nil || !slices.Contains(h.events.all(), "lifetime ended") {
				t.Fatal("the end of the run", err, h.events.all())
			}
			if out := call("task.owner.list", "", struct{}{}); out.Status != "unavailable" {
				t.Fatal("answered after the end", out.Status)
			}
		})
	}
}

// runEvents is the order in which the end of a run did things.
type runEvents struct {
	mu   sync.Mutex
	seen []string
}

func (e *runEvents) add(event string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.seen = append(e.seen, event)
}

func (e *runEvents) all() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.seen)
}

// handoffScratch is the one scratch of the run, under the identity the scripted
// provider accepts.
type handoffScratch struct {
	path   string
	events *runEvents
	opens  atomic.Int32
	mu     sync.Mutex
	closed []storeport.SelectedJoins
}

func (s *handoffScratch) Open(context.Context) (storeport.SelectedScratch, error) {
	s.opens.Add(1)
	return storeport.SelectedScratch{Path: s.path, Device: 7, Inode: 4}, nil
}

func (s *handoffScratch) Close(_ context.Context, joins storeport.SelectedJoins) error {
	s.events.add("scratch released")
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = append(s.closed, joins)
	return nil
}

func (s *handoffScratch) releases() []storeport.SelectedJoins {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.closed)
}

// heldListJournal holds a list of the journal until it is let go.
type heldListJournal struct {
	repo.AdmissionJournal
	events           *runEvents
	entered, release chan struct{}
}

func (j *heldListJournal) List(context.Context) ([]repo.ProfileTask, error) {
	if j.entered != nil {
		close(j.entered)
		<-j.release
		j.events.add("call released")
	}
	return nil, nil
}

type handoffRun struct {
	run       *container
	source    *taskReadSourceFixture
	endpoint  *connectorEndpointFixture
	call      func(string, json.RawMessage) wire.Outcome
	events    *runEvents
	journal   *heldListJournal
	directory *handoffScratch
	openings  atomic.Int32
	// ending runs inside the end of the lifetime.
	ending func()
	// opening, when set, answers instead of the one profile.
	opening error
	// rights are the launch's; nil is both.
	launch           *tasklaunch.Read
	rights           *tasklaunch.HandoffRights
	commandsOff      bool
	withoutMutations bool
}

// composeHandoff composes the read and the handoff through the task area, over
// the slot of one connector.
func composeHandoff(t *testing.T, prepare func(*handoffRun)) *handoffRun {
	t.Helper()
	h := &handoffRun{events: &runEvents{}}
	_, f, endpoint, _ := selectedReadConnectorWith(t, func(s *computerConnector, f *taskReadSourceFixture) {
		p := f.publication
		s.root.processes = func(context.Context, computercapability.Execution, processdomain.ShellInput) (computerclient.Prepared, computerclient.ObservationWorkspace, error) {
			t.Fatal("a read ran a command")
			return nil, nil, task.ErrUnavailable
		}
		profile := f.publication.f.profile
		h.source = f
		h.journal = &heldListJournal{AdmissionJournal: profile.journal.Journal, events: h.events}
		profile.journal.Journal = h.journal
		closeJournal := profile.journal.Retire
		profile.journal.Retire = func() error {
			h.events.add("lifetime ended")
			if h.ending != nil {
				h.ending()
			}
			return closeJournal()
		}
		h.directory = &handoffScratch{path: f.input.ScratchRoot, events: h.events}
		h.run = &container{lifetime: desktoplifetime.NewLifetime(context.Background()), chats: chatOwners{conversations: f.publication.f.chat.ingress}, computers: computerOwners{ingress: s.root, connector: &Connector{}}}
		area := &taskArea{lifetime: context.Background(), owned: h.run}
		area.codex.Get(func() taskCodex {
			return taskCodex{codexclient.ProfileRead{HostID: "codex", Verifier: func() codexclient.SelectionVerifier { return f.verifier }, Now: f.input.Now},
				&codexclient.Native{Verifier: func() codexclient.SelectionVerifier { return f.verifier }, Clients: f.publication.f.clients}}
		})
		area.shared.Get(func() *profilesvc.Shared[*TaskProfile] {
			return profilesvc.NewShared(h.directory, func() (*TaskProfile, error) {
				h.openings.Add(1)
				if h.opening != nil {
					return nil, h.opening
				}
				return profile, nil
			}, context.WithTimeout)
		})
		if prepare != nil {
			prepare(h)
		}
		if !h.withoutMutations {
			deps, _, _ := chatMutationDependencies()
			var err error
			s.root.mutations, err = SettingsMutations(s.root.held, s.root.root, s.root.operations, deps)
			if err != nil {
				t.Fatal(err)
			}
		}
		readRef := &sourcect.ReadReference{ThreadID: "thread-exact", TurnID: "turn-1"}
		if h.commandsOff {
			p.approval.Commands = authority.NoCommands
			p.approval.Generation++
			p.approval.Workspaces[0].GitHistoryApproved = false
			p.metadata.ComputerGeneration = "8"
			p.metadata.VerifiedWorkspaceID, p.metadata.VerifiedComputerGeneration = "", "0"
			readRef = nil
		} else {
			p.approval.Capabilities = append(p.approval.Capabilities, authority.Shell)
			p.approval.Workspaces[0].ShellVerified = true
		}
		if err := publishTaskReadMetadata(t, p, &p.metadata, readRef); err != nil {
			t.Fatal(err)
		}
		rights := tasklaunch.HandoffRights{See: true, Control: true}
		if h.rights != nil {
			rights = *h.rights
		}
		read := tasklaunch.Read{HostID: "codex", TrustedTemp: t.TempDir(), Handoff: rights}
		if h.launch != nil {
			read = *h.launch
		}
		area.compose(h.run, read)
	})
	h.source, h.endpoint = f, endpoint
	h.call = selectedReadTransport(t, endpoint)
	t.Cleanup(func() { _ = h.run.closeCodexRead() })
	return h
}

func (h *handoffRun) read() wire.Outcome {
	return h.call(selectedCodexReadMethod, json.RawMessage(`{}`))
}

func (h *handoffRun) list() wire.Outcome {
	return h.call("task.handoff.list", json.RawMessage(`{}`))
}

// closing ends the read and the handoff as a retirement does.
func (h *handoffRun) closing() <-chan error {
	done := make(chan error, 1)
	go func() { done <- h.run.closeCodexRead() }()
	return done
}

// unclaimed reports that no selected read was claimed, so no client was opened
// for one.
func (p *TaskProfile) unclaimed() bool {
	out, err := p.lifetime.Unattempted(context.Background(), profilesvc.UnattemptedQuery{Failure: task.ErrUnavailable})
	return err == nil && out.Unattempted
}

func reached(t *testing.T, what string, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatal("never reached: " + what)
	}
}

func ended(t *testing.T, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(20 * time.Second):
		t.Fatal("the run did not end its read and handoff")
		return nil
	}
}

func TestTaskHandoffCreateNeedsTheWriteCapabilityOfTheSlot(t *testing.T) {
	h := composeHandoff(t, func(h *handoffRun) { h.withoutMutations = true })
	body, err := json.Marshal(wire.TaskHandoffCreate{ProjectId: "saved-project", ExpectedRevision: "0000000000000000000000000000000000000000",
		Message: "goal", DeadlineMillis: fmt.Sprint(time.Now().Add(15 * time.Second).UnixMilli())})
	if err != nil {
		t.Fatal(err)
	}
	out, err := h.endpoint.methods["task.handoff.create"].Handle(context.Background(), envelope.Request{OperationID: "operation-1", Body: body})
	if err != nil || out.Status != "unavailable" || out.Code != task.ErrUnavailable.Error() || h.openings.Load() != 0 {
		t.Fatal("a create went past a slot that may not write", out, err, h.openings.Load())
	}
	if listed := h.list(); listed.Status != "ok" || h.openings.Load() != 1 {
		t.Fatal("the slot did not answer a read", listed)
	}
}

func TestOrdinaryHandoffOffersReadsAndCreate(t *testing.T) {
	read, err := tasklaunch.Decode(tasklaunch.Flag{Value: "codex", Count: 1}, tasklaunch.Flag{Value: t.TempDir(), Count: 1}, true)
	if err != nil {
		t.Fatal(err)
	}
	h := composeHandoff(t, func(h *handoffRun) { h.launch = read })
	if _, ok := h.endpoint.methods[selectedCodexReadMethod]; ok {
		t.Fatal("exposed unrelated provider history")
	}
	for _, action := range []string{"catalogue", "list", "status", "operation", "result", "create"} {
		if _, ok := h.endpoint.methods["task.handoff."+action]; !ok {
			t.Fatal(action)
		}
	}
	for _, action := range []string{"message", "continue", "stop", "release"} {
		if _, ok := h.endpoint.methods["task.handoff."+action]; ok {
			t.Fatal(action)
		}
	}
	if out := h.call("task.handoff.catalogue", json.RawMessage(`{}`)); out.Status != "ok" || !strings.Contains(string(out.Data), "saved-project") {
		t.Fatal(out)
	}
	if out := h.list(); out.Status != "ok" || h.openings.Load() != 1 {
		t.Fatal(out, h.openings.Load())
	}
}

// taskProfileUnclosedBoundary launches a client whose end is not known.
type taskProfileUnclosedBoundary struct{ codexclient.Boundary }

type taskProfileUnclosedProcess struct{ codexclient.Process }

func (p taskProfileUnclosedProcess) Close() error {
	_ = p.Process.Close()
	return task.ErrUnknown // Controlled missing termination proof.
}

func (b taskProfileUnclosedBoundary) Launch(ctx context.Context, s codexclient.Selection) (codexclient.Process, error) {
	process, err := b.Boundary.Launch(ctx, s)
	if err != nil {
		return nil, err
	}
	return taskProfileUnclosedProcess{process}, nil
}

// The read and the handoff use one lifetime and one scratch. Ending the run ends
// the lifetime under a read that is still in flight, joins it, and only then
// releases the scratch, once.
func TestTaskHandoffAndSelectedReadEndTogether(t *testing.T) {
	for name, clientFails := range map[string]bool{"clean": false, "a client that does not close": true} {
		t.Run(name, func(t *testing.T) {
			h := composeHandoff(t, func(h *handoffRun) {
				if !clientFails {
					return
				}
				pipe := h.source.publication.f.task.Pipe
				h.source.publication.f.clients.New = func(selected codexclient.ProfileSelection, grant func(context.Context, task.Binding) error, dispatch func(context.Context, task.Intent) error) (*codexclient.Client, error) {
					x := selected.Selection
					return codexclient.New(codexclient.Options{Selection: x, Followup: selected.Followup, Interrupt: selected.Interrupt, Boundary: taskProfileUnclosedBoundary{pipe},
						Now: func() time.Time { return x.GrantedAt.Add(time.Minute) }, Recheck: grant, RecheckDispatch: dispatch})
				}
			})
			if read, listed := h.read(), h.list(); read.Status != "ok" || listed.Status != "ok" {
				t.Fatal("the read and the handoff did not both open", read, listed)
			}
			if h.openings.Load() != 1 || h.directory.opens.Load() != 1 {
				t.Fatal("the journal or the scratch was opened twice", h.openings.Load(), h.directory.opens.Load())
			}
			h.journal.entered, h.journal.release = make(chan struct{}), make(chan struct{})
			var once sync.Once
			release := func() { once.Do(func() { close(h.journal.release) }) }
			defer release()
			lifetime := make(chan struct{})
			h.ending = func() { close(lifetime) }
			inFlight := make(chan wire.Outcome, 1)
			go func() { inFlight <- h.list() }()
			reached(t, "the call in flight", h.journal.entered)
			done := h.closing()
			reached(t, "the end of the lifetime, with a read in flight", lifetime)
			select {
			case err := <-done:
				t.Fatal("ended without the call in flight", err)
			case <-time.After(100 * time.Millisecond):
			}
			release()
			err := ended(t, done)
			<-inFlight
			if clientFails != errors.Is(err, task.ErrUnknown) || !clientFails && err != nil {
				t.Fatal("the end of the client was not told", err)
			}
			if got := h.events.all(); !slices.Equal(got, []string{"lifetime ended", "call released", "scratch released"}) {
				t.Fatal("out of order", got)
			}
			joins := storeport.SelectedJoins{OriginalClientExit: !clientFails, ReadHandlersDrained: true}
			if got := h.directory.releases(); !slices.Equal(got, []storeport.SelectedJoins{joins}) {
				t.Fatal("scratch", got)
			}
			if listed, read := h.list(), h.read(); listed.Status == "ok" || read.Status == "ok" || h.openings.Load() != 1 {
				t.Fatal("answered after the end", listed, read)
			}
		})
	}
}

// A first selected read that arrives while the run ends the shared lifetime is
// refused without a trace.
func TestTaskSelectedReadDuringTheEndOfTheHandoffLeavesNothing(t *testing.T) {
	h := composeHandoff(t, nil)
	if listed := h.list(); listed.Status != "ok" {
		t.Fatal(listed)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	h.ending = func() { close(entered); <-release }
	done := h.closing()
	reached(t, "the end of the lifetime", entered)
	read := h.read()
	close(release)
	if err := ended(t, done); err != nil {
		t.Fatal("a late first read spoiled the end of the run", err)
	}
	if read.Status == "ok" || h.source.factories.Load() != 0 {
		t.Fatal("a read opened over an ending lifetime", read)
	}
}

// A run that closes serves nothing any more by the time it waits for the read.
func TestAClosingRunWithdrawsBeforeItEndsTheRead(t *testing.T) {
	h := composeHandoff(t, nil)
	if read, listed := h.read(), h.list(); read.Status != "ok" || listed.Status != "ok" {
		t.Fatal(read, listed)
	}
	// What every read and every task call is granted from. The fence's active bit is
	// no part of it: only a bound conversation sets that, and none is bound here.
	serving := func() bool {
		_, err := h.run.computer().ingress.currentCodexAuthority(context.Background(), "codex", h.source.input.ScratchRoot)
		return err == nil
	}
	if !serving() {
		t.Fatal("nothing was served before the end")
	}
	served := true
	h.ending = func() { served = serving() }
	done := make(chan error, 1)
	go func() { done <- h.run.withdrawAndCloseRead() }()
	if err := ended(t, done); err != nil || served {
		t.Fatal("the lifetime ended under a live publication", err, served)
	}
}

// What the handoff alone knows about its end reaches the caller of the run.
func TestTaskHandoffUnknownOpeningReachesTheEndOfTheRun(t *testing.T) {
	h := composeHandoff(t, func(h *handoffRun) {
		h.opening = profilesvc.Refuse("TASK_RUNTIME_OUTCOME_UNKNOWN")
	})
	if listed := h.list(); listed.Status != "unknown" || listed.Code == nil || *listed.Code != task.ErrUnknown.Error() {
		t.Fatal("an unknown opening was told as a plain refusal", listed)
	}
	if err := ended(t, h.closing()); !errors.Is(err, task.ErrUnknown) {
		t.Fatal("the unknown opening was lost", err)
	}
}

func TestOrdinaryHandoffWithoutCommandsShowsOnlySavedWork(t *testing.T) {
	h := composeHandoff(t, func(h *handoffRun) { h.commandsOff = true })
	if out := h.list(); out.Status != "ok" {
		t.Fatal(out)
	}
	out := h.call("task.handoff.catalogue", json.RawMessage(`{}`))
	var catalogue wire.TaskHandoffCatalogue
	if out.Status != "ok" || json.Unmarshal(out.Data, &catalogue) != nil || len(catalogue.Projects) != 1 {
		t.Fatal(out)
	}
	project := catalogue.Projects[0]
	if project.ProjectId != "saved-project" || !project.See || project.Control || project.Capabilities != (wire.TaskCapabilities{}) {
		t.Fatal(project)
	}
}

func TestWithdrawalWhileTheJournalIsOpenWithholdsThePage(t *testing.T) {
	h := composeHandoff(t, func(h *handoffRun) { h.rights = &tasklaunch.HandoffRights{See: true} })
	h.journal.entered, h.journal.release = make(chan struct{}), make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(h.journal.release) }) }
	defer release()
	done := make(chan wire.Outcome, 1)
	go func() { done <- h.list() }()
	reached(t, "journal list", h.journal.entered)
	p := h.source.publication
	revoked := p.approval.Clone()
	revoked.Generation++
	revoked.Commands = authority.NoCommands
	p.store.PutApproval(revoked)
	release()
	select {
	case out := <-done:
		if out.Status == "ok" {
			t.Fatal("disclosed after withdrawal", out)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("project withdrawal blocked the read")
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
