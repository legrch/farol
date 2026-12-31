package container

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	chathistory "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/history"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	chathandoff "github.com/legrch/farol/apps/engine/modules/chat/app/services/handoff"
	chatlifecycle "github.com/legrch/farol/apps/engine/modules/chat/app/services/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/bridge"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	domainjournal "github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/browser"
	chatcodec "github.com/legrch/farol/apps/engine/modules/chat/infra/codec"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/gate"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/intent"
	handoffrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/handoff"
	chatrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/result"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/delivery"
	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	deliverydomain "github.com/legrch/farol/apps/engine/modules/computer/domain/delivery"
	ledgerdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	mutationrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/apps/engine/modules/task/inbound/peers/thread"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	desktoplifetime "github.com/legrch/farol/pkg/lifetime"
	"golang.org/x/sys/unix"
)

func TestComputerConnectorRuntimeWithdrawsIngressBeforeDrain(t *testing.T) {
	s, _, _, endpoint, in := newConnectorFixture(t)
	out := connectorOpen(t, s, "open", in)
	s.root.held.Fence.Lock()
	s.root.rootState().SetActive(true)
	previous := s.root.rootState().Revision()
	s.root.held.Fence.Unlock()
	endpoint.closing = make(chan struct{})
	endpoint.release = make(chan struct{})
	runtime := &container{computers: computerOwners{ingress: s.root, connector: s.Connector}}
	done := make(chan error, 1)
	go func() { done <- runtime.Close() }()
	<-endpoint.closing
	s.root.held.Fence.Lock()
	negative := !s.root.rootState().Active() && s.root.rootState().Revision() > previous
	s.root.held.Fence.Unlock()
	if !negative {
		close(endpoint.release)
		<-done
		t.Fatal("ingress retained positive fence during drain")
	}
	e := out.Execution
	body, _ := json.Marshal(wire.ComputerListRequest{OwnerId: e.OwnerId, SessionId: e.SessionId, TaskId: e.TaskId, TaskEpoch: e.TaskEpoch, ParticipantId: e.ParticipantId, TurnId: e.TurnId, Generation: e.Generation, CallId: "during-close", WorkspaceId: "work", RelativePath: "."})
	value, requestErr := endpoint.methods["computer.workspace.list"].Handle(context.Background(), envelope.Request{RequestID: "during-close", Body: body})
	if requestErr == nil && value != nil && value.Status == "ok" {
		close(endpoint.release)
		<-done
		t.Fatal("draining runtime disclosed data")
	}
	close(endpoint.release)
	if err := <-done; err != nil {
		t.Fatal(err)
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

// requireHandoffNames requires the Chat root's handoff names to be exactly the
// claim, pairs complete steps and the space-separated extra names.
func requireHandoffNames(t *testing.T, launch NativeLaunch, pairs int, extra string) {
	t.Helper()
	want := append([]string{"chat-handoff.claim"}, strings.Fields(extra)...)
	for index := 1; index <= pairs; index++ {
		want = append(want, fmt.Sprintf("chat-handoff-%04d.attempt", index), fmt.Sprintf("chat-handoff-%04d.commit", index))
	}
	entries, err := os.ReadDir(filepath.Join(launch.Profile.Root, "chat"))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "chat-handoff") {
			got = append(got, entry.Name())
		}
	}
	slices.Sort(want)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("handoff names %v, want %v", got, want)
	}
}

// creationRefusal makes every create directly in dir fail, as ENOSPC would,
// until restore. macOS sets the owner's immutable flag; Linux lets only root set
// one, so the write permission is withdrawn there.
func creationRefusal(dir string) (refuse, restore func() error) {
	if goruntime.GOOS == "darwin" {
		flags := func(value string) func() error {
			return func() error { return exec.Command("/usr/bin/chflags", value, dir).Run() }
		}
		return flags("uchg"), flags("nouchg")
	}
	mode := func(value os.FileMode) func() error {
		return func() error { return os.Chmod(dir, value) }
	}
	return mode(0500), mode(0700)
}

// ownDescriptor is the one descriptor of this process that refers to path.
func ownDescriptor(t *testing.T, path string) int {
	t.Helper()
	var named, held unix.Stat_t
	if err := unix.Lstat(path, &named); err != nil {
		t.Fatal(err)
	}
	var found []int
	for fd := 0; fd < 1024; fd++ {
		if unix.Fstat(fd, &held) == nil && held.Dev == named.Dev && held.Ino == named.Ino {
			found = append(found, fd)
		}
	}
	if len(found) != 1 {
		t.Fatal("descriptors of", path, found)
	}
	return found[0]
}

// Every owner of a composed runtime whose release can fail is made to fail, by
// losing its own descriptor beneath it. Each later owner is still released and
// Close reports every failure in the order of the steps, which is therefore
// the release order: ingress withdrawal, results,
// journal, access store, handoff store or fresh claim, mutation store, profile.
func TestNativeRuntimeCloseReleasesEveryOwnerInOrder(t *testing.T) {
	seed := startTraceSeed(t)
	const profileClose = "PROFILE_CLEANUP_UNKNOWN"
	stores := []string{"CHAT_RESULT_STORAGE_UNKNOWN", "CHAT_JOURNAL_UNAVAILABLE",
		"COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store)"}
	const mutationClose = "COMPUTER_MUTATION_STORE_UNAVAILABLE"
	for name, want := range map[string][]string{
		"host":  append(slices.Clone(stores), "CHAT_HANDOFF_STORE_UNKNOWN", mutationClose, profileClose),
		"fresh": append(slices.Clone(stores), "FRESH_SESSION_CLAIM_UNCONFIRMED", "close fresh-session-claim: bad file descriptor", mutationClose, profileClose),
	} {
		t.Run(name, func(t *testing.T) {
			launch := emptyProfileLaunch(t, seed)
			if name == "fresh" {
				launch.StartupMode = "fresh"
			}
			before := heldDescriptors()
			composed, err := NewNativeRuntime(context.Background(), launch, "generation-1", BuildID)
			if err != nil {
				t.Fatal(err)
			}
			root := launch.Profile.Root
			chat := filepath.Join(root, "chat")
			custody := filepath.Join(chat, "chat-handoff.claim")
			if composed.fresh != nil {
				chat, custody = composed.fresh.Root().Path, filepath.Join(chat, "fresh-session.claim")
			}
			var owned []int
			for _, path := range []string{
				filepath.Join(chat, "chat-results", "chat-results.claim"),
				filepath.Join(chat, "chat-lifecycle.claim"),
				filepath.Join(root, "computer", "computer-access.lock"),
				filepath.Join(root, "computer", ".mutation-writer.lock"),
				custody,
				filepath.Join(root, "task"),
			} {
				owned = append(owned, ownDescriptor(t, path))
			}
			for _, fd := range owned {
				if err := unix.Close(fd); err != nil {
					t.Fatal(err)
				}
			}
			closed := composed.Close()
			if closed == nil || closed.Error() != strings.Join(want, "\n") {
				t.Errorf("close failures:\n%q", strings.Split(fmt.Sprint(closed), "\n"))
			}
			if leaked := newDescriptors(before); len(leaked) != 0 {
				t.Fatalf("descriptors left open %v", leaked)
			}
		})
	}
}

func currentDeliveryStore(launch NativeLaunch) *deliveryStoreFixture {
	return &deliveryStoreFixture{value: deliverydomain.Snapshot{Revision: 1, Current: delivery.Identity{ProfileID: launch.Profile.ProfileID, OwnerID: launch.OwnerID, ComputerID: launch.ComputerID, Generation: 1}}}
}

func chatJournalBytes(t *testing.T, launch NativeLaunch) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(launch.Profile.Root, "chat", "chat-lifecycle.json"))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// requireNoSuccessor requires that the closed runtime's profile admits no next
// generation, even with the previous host's drain confirmed.
func requireNoSuccessor(t *testing.T, launch NativeLaunch) {
	t.Helper()
	launch.StoreMode, launch.HostLifetimeID, launch.ChildLaunchID, launch.PreviousHostDrainConfirmed = "open", "host-2", "child-2", true
	next, err := NewNativeRuntime(context.Background(), launch, "generation-2", BuildID)
	if next != nil {
		_ = next.Close()
		t.Fatal("a successor was admitted without a handoff")
	}
	if err == nil {
		t.Fatal("missing refusal")
	}
}

// requireSpentRetirement requires the one attempt to stay claimed with nothing
// to acknowledge and no handoff step on disk.
func requireSpentRetirement(t *testing.T, launch NativeLaunch, runtime *container) {
	t.Helper()
	if again := retirementCall(t, runtime, "core.retirement.prepare", wire.CoreRetirementPrepare{HandoffId: "second-handoff"}); again.Status != "refused" || again.Code != "CHAT_HANDOFF_REFUSED" {
		t.Fatal("second prepare", again)
	}
	ack := retirementCall(t, runtime, "core.retirement.ack", wire.CoreRetirementACK{HandoffId: "handoff-1", ReceiptDigest: strings.Repeat("a", 64)})
	if ack.Status != "refused" || ack.Code != "CHAT_HANDOFF_REFUSED" {
		t.Fatal("nothing was published to acknowledge", ack)
	}
	requireHandoffNames(t, launch, 0, "")
}

// documentQuiesced asks for a state later than any: only a retired document
// answers without one.
func documentQuiesced(t *testing.T, runtime *container) bool {
	t.Helper()
	out, err := documentNext(context.Background(), runtime, 100*time.Millisecond)
	if err != nil {
		t.Fatal("poll", err)
	}
	return out.Status == "unavailable" && out.Code == "settings_document_quiet"
}

// A failure at each position of the freeze sequence ends it there: the steps
// before it ran, none after it did, the Chat journal is retired only by a
// failure after its retirement, nothing is published and no successor is
// admitted. Step 7, the freeze of Chat admissions, fails only where step 8
// would fail too, so it leaves no trace of its own here:
// TestRetirementFreezesChatAdmissionsBeforeItsRetirement observes it.
func TestNativeRetirementFailedStepAtEachPositionEndsTheSequence(t *testing.T) {
	seed := startTraceSeed(t)
	const none = 11
	type owners struct {
		launch  NativeLaunch
		runtime *container
		reader  *nativeCodexReadFixture
		store   *deliveryStoreFixture
	}
	for name, row := range map[string]struct {
		failed int
		fault  func(*testing.T, *owners)
	}{
		"none": {failed: none},
		"task-reads": {failed: 1, fault: func(t *testing.T, o *owners) {
			o.reader.profiles.open = func() (*TaskProfile, error) {
				o.reader.opens.Add(1)
				return o.reader.source.publication.f.profile, task.ErrUnknown
			}
			out, err := o.runtime.ReadSelectedCodex(context.Background(), thread.Request{})
			nativeReadCode(t, out, err, "TASK_OBSERVATION_UNKNOWN")
		}},
		"computer-ingress": {failed: 2, fault: func(_ *testing.T, o *owners) {
			o.runtime.computer().ingress.held.Fence.Lock()
			defer o.runtime.computer().ingress.held.Fence.Unlock()
			o.runtime.computer().ingress.rootState().SetRevision(math.MaxUint64)
		}},
		"settings-delivery": {failed: 4, fault: func(t *testing.T, o *owners) {
			withDeliveryStore(t, o.runtime, deliveryLoadFault{o.store, errors.New("controlled unsettled Settings snapshot")})
		}},
		"process-drain": {failed: 5, fault: func(_ *testing.T, o *owners) {
			ledger := viewMutations(o.runtime.computer().mutations)
			// An attempt without a collector cannot be joined.
			underLedgerGate(ledger, func() {
				ledger.fixture().Put("unjoined", &settingsMutationOperation{Process: processsvc.Fixture{}.Attempt()})
			})
		}},
		"mutations": {failed: 6, fault: func(t *testing.T, o *owners) {
			ledger := viewMutations(o.runtime.computer().mutations)
			// A record that never ended keeps the retirement unknown.
			underLedgerGate(ledger, func() {
				ledger.fixture().Put("unsettled", &settingsMutationOperation{Pending: true})
			})
		}},
		"chat-admissions": {failed: 7, fault: func(t *testing.T, o *owners) {
			reader := newNativeCodexReadFixture(t)
			lost, _ := nativeReadEmptyRetirement(t, reader)
			peer := reader.source.publication.ingress.peer
			scope := journal.Scope{ProfileID: peer.ProfileId, BackendGeneration: peer.BackendGeneration}
			physical, err := browser.New(context.Background(), browser.Scope{ProfileID: scope.ProfileID, BackendGeneration: scope.BackendGeneration}, &chatComputerPhysical{}, chatComputerClock{})
			if err != nil {
				t.Fatal(err)
			}
			memory, err := result.NewMemory(context.Background(), chatRoot, scope, result.TextLimits())
			if err != nil {
				t.Fatal(err)
			}
			unsettled, err := chatlifecycle.New(context.Background(), scope, chatlifecycle.Dependencies{Gate: gate.New(), Journal: refusingRetirementJournal{lost}, Browser: physical, Results: memory, ResultBytesLimit: chatlifecycle.OutputBytesLimit, IntentDigests: intent.SHA256{}, Codec: chatcodec.Lifecycle{}})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := chatlifecycle.Retire(context.Background(), unsettled); err == nil {
				t.Fatal("retirement settled")
			}
			if _, err := unsettled.FreezeAdmissions(context.Background(), chatlifecycle.FreezeAdmissionsCommand{}); err == nil {
				t.Fatal("unsettled admissions froze")
			}
			o.runtime.chat().lifecycle = unsettled
		}},
		"chat-retirement": {failed: 8, fault: func(t *testing.T, o *owners) {
			refuse, allow := creationRefusal(filepath.Join(o.launch.Profile.Root, "chat"))
			t.Cleanup(func() {
				if err := allow(); err != nil {
					t.Error("restore the Chat directory:", err)
				}
			})
			if err := refuse(); err != nil {
				t.Fatal(err)
			}
		}},
		"browser-polling": {failed: 9, fault: func(t *testing.T, o *owners) {
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan struct{})
			t.Cleanup(func() { cancel(); <-done })
			lease := bridge.Lease{Identity: bridge.Identity{ProfileID: o.launch.Profile.ProfileID, OwnerID: o.launch.OwnerID, SessionID: "session", TaskID: "task", TurnID: "turn", OperationID: "operation", TurnGeneration: 1}, BackendGeneration: "generation-1", SlotOrdinal: 1, SlotGeneration: 1}
			var refused error
			go func() {
				defer close(done)
				_, refused = o.runtime.chat().browser.Exchange(ctx, bridge.DisposeCommand{Lease: lease, DeadlineMillis: uint64(time.Now().Add(10 * time.Second).UnixMilli())})
			}()
			deadline := time.Now().Add(5 * time.Second)
			for o.runtime.chat().browser.State().Live == 0 {
				select {
				case <-done:
					t.Fatal("browser call refused", refused)
				default:
				}
				if time.Now().After(deadline) {
					t.Fatal("browser call never registered")
				}
				time.Sleep(time.Millisecond)
			}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			// Composed here: an injected fault may also fail Close.
			launch := statefulLaunch(t, emptyProfileLaunch(t, seed))
			before := heldDescriptors()
			runtime, err := NewNativeRuntime(context.Background(), launch, "generation-1", BuildID)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = runtime.Close() })
			o := &owners{launch: launch, runtime: runtime, reader: newNativeCodexReadFixture(t), store: currentDeliveryStore(launch)}
			runtime.task().codexRead = o.reader.run.task().codexRead
			withDeliveryStore(t, runtime, o.store)
			journal := chatJournalBytes(t, launch)
			if row.fault != nil {
				row.fault(t, o)
			}
			opened := o.reader.opens.Load()
			out := retirementCall(t, runtime, "core.retirement.prepare", wire.CoreRetirementPrepare{HandoffId: "handoff-1"})
			status, code := "unknown", "NATIVE_RETIREMENT_UNKNOWN"
			if row.failed == none {
				status, code = "ok", ""
			}
			if out.Status != status || out.Code != code {
				t.Errorf("answer %q %q", out.Status, out.Code)
			}
			ledger := viewMutations(runtime.computer().mutations)
			ran := map[int]bool{}
			ran[2] = runtime.computer().ingress.rootState().Retiring()
			_, admitted := runtime.chat().historyAuthority.AdmitHistoryRead(context.Background())
			ran[3] = admitted != nil
			ran[4] = o.store.reads > 0
			editLedgerState(ledger, func(v *ledgerdomain.State) {
				ran[5] = v.Draining
				// A drain that fails freezes the ledger itself, so the next step
				// leaves no trace of its own after it.
				if row.failed != 5 {
					ran[6] = v.Frozen
				}
			})
			ran[8] = !bytes.Equal(journal, chatJournalBytes(t, launch))
			ran[9] = runtime.chat().browser.State().Quiesced
			// The last step, the end of the document's waits, has no way to fail.
			ran[10] = documentQuiesced(t, runtime)
			if row.failed != 1 {
				_, _ = runtime.ReadSelectedCodex(context.Background(), thread.Request{})
				ran[1] = o.reader.opens.Load() == opened
			}
			for step, got := range ran {
				if step != row.failed && got != (step < row.failed) {
					t.Errorf("step %d ran: %v", step, got)
				}
			}
			if row.failed == none {
				requireHandoffNames(t, launch, 1, "")
				return
			}
			requireSpentRetirement(t, launch, runtime)
			_ = runtime.Close()
			if leaked := newDescriptors(before); len(leaked) != 0 {
				t.Errorf("descriptors left open %v", leaked)
			}
			requireNoSuccessor(t, launch)
		})
	}
}

// closeProbeGate is a Gate that reports each entry, so a test can read what
// runtime Close has already done when it reaches that owner.
type closeProbeGate struct {
	mu      sync.Mutex
	entered func()
}

func (g *closeProbeGate) Lock() {
	g.mu.Lock()
	if g.entered != nil {
		g.entered()
	}
}

func (g *closeProbeGate) Unlock() { g.mu.Unlock() }

// Historical read authority is revoked first, while the lifetime is still live,
// and the lifetime is cancelled after it.
func TestRuntimeCloseRevokesHistoryBeforeItCancels(t *testing.T) {
	rt := &container{lifetime: desktoplifetime.NewLifetime(context.Background()), computers: computerOwners{connector: &Connector{}}}
	lifetime := rt.lifetime.Context()
	var seen []string
	note := func(step string) {
		state := " live"
		if lifetime.Err() != nil {
			state = " cancelled"
		}
		seen = append(seen, step+state)
	}
	history := &closeProbeGate{}
	authority, err := chathistory.New(context.Background(), capability.HistoryReadScope{ProfileID: "profile", BackendGeneration: "backend", OwnerID: "owner"}, history, func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	history.entered = func() { note("history") }
	rt.chat().historyAuthority = authority
	if err := rt.Close(); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(seen, ","); got != "history live" || lifetime.Err() == nil {
		t.Fatal("close order", got)
	}
}

// Chat admissions freeze only after the connector is shut down, and while the
// durable result store is still open. The connector's endpoint close is a
// barrier the freeze must not pass.
func TestRuntimeCloseFreezesChatAfterTheConnectorAndBeforeResults(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		connector, _, _, _, _ := connectorMutationFixture(t)
		endpoint := connectorEndpointOf(t, connector)
		entered, release := make(chan struct{}), make(chan struct{})
		endpoint.closing, endpoint.release = entered, release
		rt := &container{computers: computerOwners{connector: connector.Connector}}
		scope := domainjournal.Scope{ProfileID: "profile", BackendGeneration: "backend"}
		root, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(root, 0700); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(root)
		if err != nil {
			t.Fatal(err)
		}
		st := info.Sys().(*syscall.Stat_t)
		retained, err := result.NewNative(context.Background(), context.Background(), result.Root{Path: root, ProfileID: "profile", Identity: domainjournal.Root{Device: uint64(st.Dev), Inode: uint64(st.Ino), OwnerUID: st.Uid}}, scope, result.TextLimits(), "create")
		if err != nil {
			t.Fatal(err)
		}
		admissions := &closeProbeGate{}
		memory, err := result.NewMemory(context.Background(), chatRoot, scope, result.TextLimits())
		if err != nil {
			t.Fatal(err)
		}
		physical, err := browser.New(context.Background(), browser.Scope{ProfileID: scope.ProfileID, BackendGeneration: scope.BackendGeneration}, &chatComputerPhysical{}, chatComputerClock{})
		if err != nil {
			t.Fatal(err)
		}
		rt.chat().lifecycle, err = chatlifecycle.New(context.Background(), scope, chatlifecycle.Dependencies{Gate: admissions, Journal: &chatComputerJournal{}, Browser: physical, Results: memory, ResultBytesLimit: chatlifecycle.OutputBytesLimit, IntentDigests: intent.SHA256{}, Codec: chatcodec.Lifecycle{}})
		if err != nil {
			t.Fatal(err)
		}
		rt.chat().results = retained
		var frozen []string
		admissions.entered = func() {
			state := "open"
			if _, err := retained.Read(context.Background(), store.ResultRead{}); errors.Is(err, result.Unavailable) {
				state = "closed"
			}
			frozen = append(frozen, "results "+state)
		}
		closed := make(chan error, 1)
		go func() { closed <- rt.Close() }()
		synctest.Wait()
		select {
		case <-entered:
		default:
			t.Fatal("connector shutdown not entered")
		}
		if len(frozen) != 0 {
			t.Fatal("chat froze before the connector was shut down", frozen)
		}
		close(release)
		synctest.Wait()
		select {
		case err := <-closed:
			if err != nil {
				t.Fatal(err)
			}
		default:
			t.Fatal("close did not return after the connector")
		}
		if strings.Join(frozen, ",") != "results open" {
			t.Fatal("chat freeze order", frozen)
		}
		if _, err := retained.Read(context.Background(), store.ResultRead{}); !errors.Is(err, result.Unavailable) {
			t.Fatal("results left open", err)
		}
	})
}

// A retirement that is refused because the journal has no physical root still
// leaves Chat admissions closed.
func TestRefusedRetirementLeavesChatAdmissionsFrozen(t *testing.T) {
	connector, _, _, _, _ := connectorMutationFixture(t)
	ctx := context.Background()
	scope := domainjournal.Scope{ProfileID: "profile", BackendGeneration: "backend"}
	chat, err := chatlifecycle.New(ctx, scope, chatlifecycle.Dependencies{Gate: gate.New(), Journal: &nativeReadRetirementJournal{}})
	if err != nil {
		t.Fatal(err)
	}
	rt := &container{chats: chatOwners{lifecycle: chat}, computers: computerOwners{ingress: connector.root, connector: connector.Connector}}
	if _, err := rt.freezeForRetirement(ctx); err != chatlifecycle.Unavailable {
		t.Fatal("retirement of a journal without a root", err)
	}
	binding := turn.TurnBinding{ProfileID: "profile", BackendGeneration: "backend", OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 1, ParticipantID: "participant", TurnID: "turn", OperationID: "after-freeze", TurnGeneration: 1}
	if _, err := chatlifecycle.For(chat).Admit(ctx, binding, strings.Repeat("a", 64)); err != chatlifecycle.Code("CHAT_LIFECYCLE_FROZEN") {
		t.Fatal("admissions stayed open", err)
	}
}

// A failed step never stops a later one: every owner of this fixture is still
// released, and their failures are joined in the order of the steps. The result
// store, the access store, the fresh session and the profile are not in it.
func TestRuntimeCloseRunsEveryStepAndJoinsTheFailuresInCloseOrder(t *testing.T) {
	connector, _, _, _, _ := connectorMutationFixture(t)
	connectorEndpointOf(t, connector).fail = true
	ledger := connector.mutations()
	connector.root.held.Fence.Lock()
	connector.root.rootState().SetRevision(math.MaxUint64)
	connector.root.held.Fence.Unlock()

	reader := newNativeCodexReadFixture(t)
	reader.profiles.open = func() (*TaskProfile, error) {
		return reader.source.publication.f.profile, task.ErrUnknown
	}
	out, err := reader.run.ReadSelectedCodex(context.Background(), thread.Request{})
	nativeReadCode(t, out, err, "TASK_OBSERVATION_UNKNOWN")

	// A lost journal retirement leaves the Chat lifecycle unsettled.
	chat := newNativeCodexReadFixture(t)
	journal, _ := nativeReadEmptyRetirement(t, chat)
	scope := domainjournal.Scope{ProfileID: chat.source.publication.ingress.peer.ProfileId, BackendGeneration: chat.source.publication.ingress.peer.BackendGeneration}
	physical, err := browser.New(context.Background(), browser.Scope{ProfileID: scope.ProfileID, BackendGeneration: scope.BackendGeneration}, &chatComputerPhysical{}, chatComputerClock{})
	if err != nil {
		t.Fatal(err)
	}
	memory, err := result.NewMemory(context.Background(), chatRoot, scope, result.TextLimits())
	if err != nil {
		t.Fatal(err)
	}
	unsettled, err := chatlifecycle.New(context.Background(), scope, chatlifecycle.Dependencies{Gate: gate.New(), Journal: refusingRetirementJournal{journal}, Browser: physical, Results: memory, ResultBytesLimit: chatlifecycle.OutputBytesLimit, IntentDigests: intent.SHA256{}, Codec: chatcodec.Lifecycle{}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := chatlifecycle.Retire(context.Background(), unsettled); err == nil {
		t.Fatal("retirement settled")
	}

	rt := &container{chats: chatOwners{lifecycle: unsettled, journal: &chatrepo.Repository{}, handoffRepo: &handoffrepo.Repository{}}, computers: computerOwners{mutations: ledger.writeOwner, ingress: connector.root, connector: connector.Connector, mutationStore: &mutationrepo.Repository{}}, tasks: taskOwners{codexRead: reader.run.task().codexRead}}
	closed := rt.Close()
	want := strings.Join([]string{
		// The run withdraws its publication before it ends the read, so a read that
		// ends slowly is never waited for under a live one.
		"COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store)",
		"TASK_OUTCOME_UNKNOWN",
		"unsettled endpoint",
		"CHAT_LIFECYCLE_UNSETTLED",
		"CHAT_JOURNAL_INVALID",
		"CHAT_HANDOFF_STORE_INVALID",
		"COMPUTER_MUTATION_STORE_UNAVAILABLE",
	}, "\n")
	if closed == nil || closed.Error() != want {
		t.Fatalf("close failures:\n%v", closed)
	}
	if again := rt.Close(); again != closed {
		t.Fatal("a second close ran again", again)
	}
}

// Close runs once. A concurrent caller waits for it and receives its error, and
// the runtime refuses new work from before the first step.
func TestRuntimeCloseRefusesNewWorkFromItsStartAndAnotherCallerWaits(t *testing.T) {
	chat := newChatComputerFixture(t)
	computer, _, _, _ := chat.computer(t)
	exchange, err := BrowserExchange(context.Background(), chat.ingress.Peer())
	if err != nil {
		t.Fatal(err)
	}
	connector, _, _, _, _ := connectorMutationFixture(t)
	endpoint := connectorEndpointOf(t, connector)
	entered, held := make(chan struct{}), make(chan struct{})
	endpoint.closing, endpoint.release = entered, held
	release := sync.OnceFunc(func() { close(held) })
	defer release()
	rt := &container{chats: chatOwners{conversations: chat.ingress, browser: exchange, journal: &chatrepo.Repository{}}, computers: computerOwners{ingress: computer, connector: connector.Connector}}
	if methods, err := rt.Methods(); err != nil || len(methods) == 0 {
		t.Fatal("open runtime refused its methods", err)
	}
	first, second := make(chan error, 1), make(chan error, 1)
	go func() { first <- rt.Close() }()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("close did not reach the connector shutdown")
	}
	if methods, err := rt.Methods(); methods != nil || err == nil || err.Error() != "native_runtime_unavailable" {
		t.Fatal("closing runtime served its methods", err)
	}
	go func() { second <- rt.Close() }()
	select {
	case err := <-first:
		t.Fatal("close passed the held connector", err)
	case err := <-second:
		t.Fatal("concurrent close did not wait", err)
	case <-time.After(50 * time.Millisecond):
	}
	release()
	a, b := <-first, <-second
	if a == nil || a != b || rt.Close() != a {
		t.Fatal("callers did not share the one close error", a, b)
	}
}

// lostHandoffStore publishes and then loses the reply.
type lostHandoffStore struct {
	*nativeReadHandoffStore
	fences int
}

func (s *lostHandoffStore) Publish(ctx context.Context, expected [32]byte, record handoff.Record) (*handoff.Head, error) {
	if _, err := s.nativeReadHandoffStore.Publish(ctx, expected, record); err != nil {
		return nil, err
	}
	return nil, errors.New("publication reply lost")
}

func (s *lostHandoffStore) Fence(context.Context) error {
	s.fences++
	return nil
}

// refusingRetirementJournal loses the retirement publication of the journal.
type refusingRetirementJournal struct{ *nativeReadRetirementJournal }

func (j refusingRetirementJournal) Retire(context.Context, domainjournal.RetirementWrite) (*domainjournal.RetirementReceipt, error) {
	j.retireCalls++
	return nil, errors.New("retirement reply lost")
}

// A publication whose reply is lost is unknown, fenced and never published
// again: the one prepare stays claimed and nothing can be acknowledged.
func TestRetirementLostPublicationStaysUnknownAndIsNeverRetried(t *testing.T) {
	f := newNativeCodexReadFixture(t)
	journal, store := nativeReadEmptyRetirement(t, f)
	lost := &lostHandoffStore{nativeReadHandoffStore: store}
	service, err := chathandoff.New(lost)
	if err != nil {
		t.Fatal(err)
	}
	f.run.chat().retirement = (&chatArea{freeze: f.run.freezeForRetirement, release: f.run.closeCodexRead, handoffs: service, binding: nativeReadBinding(f)}).retirement()
	out := retirementCall(t, f.run, "core.retirement.prepare", wire.CoreRetirementPrepare{HandoffId: "lost-handoff"})
	if out.Status != "unknown" || out.Code != "CHAT_HANDOFF_UNKNOWN" || out.Data != nil {
		t.Fatal("lost publication", out)
	}
	if journal.retireCalls != 1 || store.publishes != 1 || lost.fences != 1 {
		t.Fatal("lost publication was kept or repeated", journal.retireCalls, store.publishes, lost.fences)
	}
	out = retirementCall(t, f.run, "core.retirement.prepare", wire.CoreRetirementPrepare{HandoffId: "second-handoff"})
	if out.Status != "refused" || out.Code != "CHAT_HANDOFF_REFUSED" {
		t.Fatal("second prepare", out)
	}
	digest := fmt.Sprintf("%x", store.head.Record.Publication.ReceiptDigest)
	out = retirementCall(t, f.run, "core.retirement.ack", wire.CoreRetirementACK{HandoffId: "lost-handoff", ReceiptDigest: digest})
	if out.Status != "refused" || out.Code != "CHAT_HANDOFF_REFUSED" {
		t.Fatal("unpublished ACK", out)
	}
	if journal.retireCalls != 1 || store.publishes != 1 {
		t.Fatal("unknown publication was retried", journal.retireCalls, store.publishes)
	}
}

// An unknown close of the original reader ends the sequence before the next
// owner is touched, although every later step would succeed.
func TestRetirementUnknownReaderCloseFreezesNothingElse(t *testing.T) {
	f := newNativeCodexReadFixture(t)
	f.profiles.open = func() (*TaskProfile, error) {
		f.opens.Add(1)
		return f.source.publication.f.profile, task.ErrUnknown
	}
	out, err := f.run.ReadSelectedCodex(context.Background(), thread.Request{})
	nativeReadCode(t, out, err, "TASK_OBSERVATION_UNKNOWN")
	journal, store := nativeReadEmptyRetirement(t, f)
	prepared := retirementCall(t, f.run, "core.retirement.prepare", wire.CoreRetirementPrepare{HandoffId: "unknown-reader"})
	if prepared.Status != "unknown" || prepared.Code != "NATIVE_RETIREMENT_UNKNOWN" {
		t.Fatal("unknown reader close", prepared)
	}
	if f.run.computer().ingress.rootState().Retiring() || f.run.chat().browser.State().Quiesced || journal.retireCalls != 0 || store.publishes != 0 {
		t.Fatal("a later owner was frozen after an unknown close", journal.retireCalls, store.publishes)
	}
}
