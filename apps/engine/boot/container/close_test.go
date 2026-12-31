package container

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	handoffowner "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/handoff"
	chatlifecycle "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/clients/browser"
	chatcodec "github.com/legrch/farol/apps/engine/modules/chat/infra/codec"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/gate"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/intent"
	chatrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/repos/result"
	deliverydomain "github.com/legrch/farol/apps/engine/modules/computer/domain/delivery"
	ledgerdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/tests/support/memoryresults"
	"golang.org/x/sys/unix"
)

// These memory ports supply labelled CPU persistence for a real empty Chat
// lifecycle and handoff capability. They establish no native journal/host proof.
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
	return nil, handoff.Refused
}

func (*nativeReadHandoffStore) HistoryFind(context.Context, repo.HistoryAnchor, string, handoff.HistoryKey) (*repo.HistoryMatch, error) {
	return nil, handoff.Refused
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
		return nil, handoff.Refused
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
	return nil, handoff.Refused
}

func nativeReadEmptyRetirement(t *testing.T, f *handoffRun) (*nativeReadRetirementJournal, *nativeReadHandoffStore) {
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
	retained, err := memoryresults.New(ctx, root, scope, result.TextLimits())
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
	service, err := handoffowner.New(store)
	if err != nil {
		t.Fatal(err)
	}
	f.run.computer().ingress = f.source.publication.ingress
	f.run.chat().retirement = (&chatArea{freeze: f.run.ending().Retire, release: f.run.ending().Handoff, handoffs: service, binding: nativeReadBinding(f)}).retirement()
	return journal, store
}

// nativeReadBinding is the binding of the CPU handoff of f's backend.
func nativeReadBinding(f *handoffRun) handoff.Binding {
	peer := f.source.publication.ingress.peer
	return handoff.Binding{ProfileID: peer.ProfileId, BackendGeneration: peer.BackendGeneration, BuildID: "cpu-build", HostLifetimeID: "cpu-host", ChildLaunchID: "cpu-child", ParentRoot: journal.Root{Device: 1, Inode: 2, OwnerUID: 501}, ChatRoot: journal.Root{Device: 1, Inode: 3, OwnerUID: 501}}
}

// nativeReadPublished is a backend that has published its retirement over a
// handoff of its own, with what it published.
func nativeReadPublished(t *testing.T) (*handoffRun, *nativeReadHandoffStore, wire.CoreRetirementPrepared) {
	t.Helper()
	f := composeHandoff(t, nil)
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
			composed, err := composed(launch, "generation-1")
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
	return &deliveryStoreFixture{value: deliverydomain.Snapshot{Revision: 1, Current: deliverydomain.Identity{ProfileID: launch.Profile.ProfileID, OwnerID: launch.OwnerID, ComputerID: launch.ComputerID, Generation: 1}}}
}

func chatJournalBytes(t *testing.T, launch NativeLaunch) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(launch.Profile.Root, "chat", "chat-lifecycle.json"))
	if err != nil {
		t.Fatal(err)
	}
	return data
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

// Over the real engine a retirement passes every owner: the answer is clean, the
// Chat journal is retired and one handoff is published. The order and the first
// failed step are tested beside the drain capability.
func TestNativeRetirementRunsEveryStep(t *testing.T) {
	seed := startTraceSeed(t)
	// Composed here: an injected fault may also fail Close.
	launch := statefulLaunch(t, emptyProfileLaunch(t, seed))
	runtime, err := composed(launch, "generation-1")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = runtime.Close() })
	handoff, deliveries := composeHandoff(t, nil), currentDeliveryStore(launch)
	runtime.task().handoff, runtime.task().owner = handoff.run.task().handoff, handoff.run.task().owner
	withDeliveryStore(t, runtime, deliveries)
	journal := chatJournalBytes(t, launch)
	out := retirementCall(t, runtime, "core.retirement.prepare", wire.CoreRetirementPrepare{HandoffId: "handoff-1"})
	if out.Status != "ok" || out.Code != "" {
		t.Errorf("answer %q %q", out.Status, out.Code)
	}
	_, admitted := runtime.chat().historyAuthority.AdmitHistoryRead(context.Background())
	drained, frozen := false, false
	editLedgerState(viewMutations(runtime.computer().mutations), func(v *ledgerdomain.State) { drained, frozen = v.Draining, v.Frozen })
	// An ended handoff opens nothing for a call.
	_ = handoff.list()
	for step, ran := range map[string]bool{
		"task handoff":      handoff.openings.Load() == 0,
		"computer ingress":  runtime.computer().ingress.rootState().Retiring(),
		"history":           admitted != nil,
		"settings delivery": deliveries.reads > 0,
		"process drain":     drained,
		"mutations":         frozen,
		"chat retirement":   !bytes.Equal(journal, chatJournalBytes(t, launch)),
		"browser polling":   runtime.chat().browser.State().Quiesced,
		"settings document": documentQuiesced(t, runtime),
	} {
		if !ran {
			t.Error("did not run:", step)
		}
	}
	requireHandoffNames(t, launch, 1, "")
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

// A publication whose reply is lost is unknown, fenced and never published
// again: the one prepare stays claimed and nothing can be acknowledged.
func TestRetirementLostPublicationStaysUnknownAndIsNeverRetried(t *testing.T) {
	f := composeHandoff(t, nil)
	journal, store := nativeReadEmptyRetirement(t, f)
	lost := &lostHandoffStore{nativeReadHandoffStore: store}
	service, err := handoffowner.New(lost)
	if err != nil {
		t.Fatal(err)
	}
	f.run.chat().retirement = (&chatArea{freeze: f.run.ending().Retire, release: f.run.ending().Handoff, handoffs: service, binding: nativeReadBinding(f)}).retirement()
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

// An unknown end of the handoff ends the sequence before the next owner is
// touched, although every later step would succeed.
func TestRetirementUnknownHandoffEndFreezesNothingElse(t *testing.T) {
	f := unendedHandoff(t)
	journal, store := nativeReadEmptyRetirement(t, f)
	prepared := retirementCall(t, f.run, "core.retirement.prepare", wire.CoreRetirementPrepare{HandoffId: "unknown-handoff"})
	if prepared.Status != "unknown" || prepared.Code != "NATIVE_RETIREMENT_UNKNOWN" {
		t.Fatal("unknown end of the handoff", prepared)
	}
	if f.run.computer().ingress.rootState().Retiring() || f.run.chat().browser.State().Quiesced || journal.retireCalls != 0 || store.publishes != 0 {
		t.Fatal("a later owner was frozen after an unknown end", journal.retireCalls, store.publishes)
	}
}
