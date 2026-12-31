package container

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	chathistory "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/history"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	chatlifecycle "github.com/legrch/farol/apps/engine/modules/chat/app/services/lifecycle"
	domainjournal "github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/browser"
	chatcodec "github.com/legrch/farol/apps/engine/modules/chat/infra/codec"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/gate"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/intent"
	handoffrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/handoff"
	chatrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/result"
	mutationrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/apps/engine/modules/task/inbound/peers/thread"
	desktoplifetime "github.com/legrch/farol/pkg/lifetime"
)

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

// A runtime that lacks a required owner offers no method at all.
func TestIncompleteRuntimeOffersNoMethods(t *testing.T) {
	chat := newChatComputerFixture(t)
	computer, _, _, _ := chat.computer(t)
	exchange, err := BrowserExchange(context.Background(), chat.ingress.Peer())
	if err != nil {
		t.Fatal(err)
	}
	for name, rt := range map[string]*container{"absent": nil, "zero": {}, "no ingress": {chats: chatOwners{conversations: chat.ingress, browser: exchange}}, "no browser": {chats: chatOwners{conversations: chat.ingress}, computers: computerOwners{ingress: computer}}, "no conversation": {chats: chatOwners{browser: exchange}, computers: computerOwners{ingress: computer}}} {
		if methods, err := rt.Methods(); methods != nil || err == nil || err.Error() != "native_runtime_unavailable" {
			t.Fatal(name, len(methods), err)
		}
	}
	var absent *container
	if err := absent.Close(); err != nil {
		t.Fatal("an absent runtime has nothing to release", err)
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
