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
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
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
	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	selftestsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/selftest"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	mutationrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation"
	stageinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/stage"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/apps/engine/modules/task/inbound/peers/thread"
	desktoplifetime "github.com/legrch/farol/pkg/lifetime"
)

// Runtime Close cancels the original parent, waits for it, and then joins the
// collectors of that parent's own shell children before closing the journal:
// the quick and cancel checks of every plan version and the version four Git
// check. A foreign operation is never joined (B-P9-JOIN).
func TestRuntimeCloseJoinsEverySelfTestCollectorOfTheOriginalParent(t *testing.T) {
	const run = "00000000-0000-4000-8000-000000000001"
	v1, _ := selfTestIDsV1(run)
	v2, _ := selfTestIDsV2(run)
	v3, _ := selfTestIDsV3(run)
	v4, _ := selfTestIDsV4(run)
	for _, scenario := range []struct {
		name, child string
		joined      bool
	}{
		{"version one quick", v1.Quick, true},
		{"version two cancel", v2.Cancel, true},
		{"version three cancel", v3.Cancel, true},
		{"version four quick", v4.Quick, true},
		{"version four cancel", v4.Cancel, true},
		{"version four git", v4.GitVersion, true},
		{"version four git cancel", v4.GitVersionCancel, false},
		{"foreign operation", "00000000-0000-4000-8000-000000000009-st2-quick", false},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				done := make(chan struct{})
				ledger := withLedger(&SettingsMutationIngress{}, map[string]*settingsMutationOperation{
					scenario.child: {Process: processsvc.Fixture{CollectionDone: done}.Attempt()},
				})
				parent, cancel := context.WithCancel(context.Background())
				defer cancel()
				if !ledger.beginSelfTestParent(run, cancel) {
					t.Fatal("parent refused")
				}
				rt := &container{computers: computerOwners{mutations: ledger.writeOwner, connector: &Connector{}}}
				closed := make(chan error, 1)
				go func() { closed <- rt.Close() }()
				synctest.Wait()
				if parent.Err() == nil {
					t.Fatal("close did not cancel the original parent")
				}
				select {
				case err := <-closed:
					t.Fatal("close did not wait for the original parent", err)
				default:
				}
				finishParent(ledger.selftest, true)
				synctest.Wait()
				select {
				case err := <-closed:
					if scenario.joined {
						t.Fatal("close did not join the original child collector", err)
					}
					if err != nil {
						t.Fatal(err)
					}
					close(done)
					return
				default:
					if !scenario.joined {
						t.Fatal("close joined a collector that is not the original parent's own child")
					}
				}
				close(done)
				synctest.Wait()
				select {
				case err := <-closed:
					if err != nil {
						t.Fatal(err)
					}
				default:
					t.Fatal("close did not return after the original collector finished")
				}
			})
		})
	}
}

// closeLog records the order of the self-test phases runtime Close reaches.
type closeLog struct {
	mu      sync.Mutex
	entries []string
}

func (l *closeLog) add(entry string) {
	l.mu.Lock()
	l.entries = append(l.entries, entry)
	l.mu.Unlock()
}

func (l *closeLog) read() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Join(l.entries, ",")
}

type closeLogCustody struct{ log *closeLog }

func (c closeLogCustody) Check(mutation.DirectoryIdentity) error { return nil }

func (c closeLogCustody) Close() error { c.log.add("custody close"); return nil }

// closeLogGate is the diagnostic parent's Gate, logging every entry before
// it locks: the parent wait, the collectors' read of the original parent and
// every other parent operation enter through it.
type closeLogGate struct {
	mu  sync.Mutex
	log *closeLog
}

func (g *closeLogGate) Lock() { g.log.add("parent gate"); g.mu.Lock() }

func (g *closeLogGate) Unlock() { g.mu.Unlock() }

// closeFixture is a runtime whose Close the order pins drive: a connector
// whose endpoint close blocks until release, a parent whose Gate logs, a
// held stage, a run keeping custody that logs its close, and the original
// parent's quick shell check with its collector still running.
type closeFixture struct {
	rt                               *container
	log                              *closeLog
	owner                            *stageinfra.Owner
	ownerActive, collector           chan struct{}
	stage                            *selftestsvc.Stage
	shutdownEntered, shutdownRelease chan struct{}
	closed                           chan error
}

func newCloseFixture(t *testing.T) *closeFixture {
	t.Helper()
	const run = "00000000-0000-4000-8000-000000000001"
	ids, _ := selfTestIDsV2(run)
	f := &closeFixture{log: &closeLog{}, ownerActive: make(chan struct{}), collector: make(chan struct{}),
		shutdownEntered: make(chan struct{}), shutdownRelease: make(chan struct{}), closed: make(chan error, 1)}
	connector, _, _, _, _ := connectorMutationFixture(t)
	endpoint := connectorEndpointOf(t, connector)
	endpoint.closing, endpoint.release = f.shutdownEntered, f.shutdownRelease
	ledger := connector.mutations()
	f.owner = stageinfra.Fixture{Active: f.ownerActive}.Owner()
	// The held stage is reserved by the attempt's own record, which then goes.
	underLedgerGate(ledger, func() {
		ledger.fixture().Put(run, &settingsMutationOperation{Pending: true, Path: mutation.ScratchPath(run), Stage: selftestsvc.AttemptFixture{}.Attempt()})
	})
	selftestsvc.Bind(ledger.selftest, true, f.owner, context.Background())
	stage, err := selftestsvc.Reserve(context.Background(), ledger.selftest, run, "")
	if err != nil {
		t.Fatal("stage refused", err)
	}
	f.stage = stage
	underLedgerGate(ledger, func() {
		ledger.fixture().Delete(run)
		ledger.fixture().Put(ids.Quick, &settingsMutationOperation{Process: processsvc.Fixture{CollectionDone: f.collector}.Attempt()})
	})
	if !ledger.beginSelfTestParent(run, func() { f.log.add("parent cancel") }) {
		t.Fatal("parent refused")
	}
	selftestsvc.SetParentGate(ledger.selftest, &closeLogGate{log: f.log})
	underLedgerGate(ledger, func() {
		state := ledger.staging()
		held := selftestsvc.RunFixtureFor(context.Background(), ledger.selftest, "", "", func() { f.log.add("run cancel") })
		editRun(held, func(r *selftestsvc.RunFixture) { r.ScratchCustody = closeLogCustody{log: f.log} })
		state.SetRun(held)
	})
	f.rt = &container{computers: computerOwners{mutations: ledger.writeOwner, stageOwner: f.owner, connector: connector.Connector}}
	return f
}

func (f *closeFixture) start() { go func() { f.closed <- f.rt.Close() }() }

// step waits until Close blocks again and checks the phases it reached,
// whether the connector shutdown was entered, and that Close has not
// returned.
func (f *closeFixture) step(t *testing.T, name, want string, shutdown bool) {
	t.Helper()
	synctest.Wait()
	if got := f.log.read(); got != want {
		t.Fatalf("%s: phases %q, want %q", name, got, want)
	}
	select {
	case <-f.shutdownEntered:
		if !shutdown {
			t.Fatal(name, ": connector shutdown entered early")
		}
	default:
		if shutdown {
			t.Fatal(name, ": connector shutdown not entered")
		}
	}
	select {
	case err := <-f.closed:
		t.Fatal(name, ": close returned early", err)
	default:
	}
}

func (f *closeFixture) finish(t *testing.T) {
	t.Helper()
	close(f.collector)
	synctest.Wait()
	select {
	case err := <-f.closed:
		if err != nil {
			t.Fatal(err)
		}
	default:
		t.Fatal("close did not return after the collectors")
	}
}

// Runtime Close runs the self-test phases in one order: close stage admission
// and cancel the run, stop the parent, close the stage owner, join the stage,
// wait for the parent, close the run's custody, shut the connector down and
// only then join the parent's collectors. Each wait is observed on its own:
// the parent Gate logs the parent wait's entry, and the connector's endpoint
// close is a barrier the collectors' join must not pass.
func TestRuntimeCloseRunsSelfTestPhasesInOrder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newCloseFixture(t)
		f.start()
		started := "run cancel,parent gate,parent cancel"
		f.step(t, "stage owner", started, false)
		ledger := viewMutations(f.rt.computer().mutations)
		ledger.fixture().Gate().Lock()
		closing := ledger.staging().StageClosed()
		ledger.fixture().Gate().Unlock()
		ownerClosing := stageinfra.FixtureClosing(f.owner)
		if !closing || !ownerClosing {
			t.Fatal("admission or stage owner not closed first", closing, ownerClosing)
		}
		close(f.ownerActive)
		f.step(t, "stage join", started, false)
		f.stage.Release()
		f.step(t, "parent wait", started+",parent gate", false)
		finishParent(ledger.selftest, true)
		f.step(t, "connector shutdown", started+",parent gate,parent gate,custody close", true)
		close(f.shutdownRelease)
		f.step(t, "collectors", started+",parent gate,parent gate,custody close,parent gate", true)
		f.finish(t)
	})
}

// A parent that already finished does not let Close pass the stage join:
// nothing after it runs while the stage is still held.
func TestRuntimeCloseJoinsAHeldStageAfterTheParentFinished(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newCloseFixture(t)
		finishParent(viewMutations(f.rt.computer().mutations).selftest, false)
		close(f.ownerActive)
		f.start()
		started := "parent gate,run cancel,parent gate"
		f.step(t, "stage join", started, false)
		f.stage.Release()
		f.step(t, "connector shutdown", started+",parent gate,custody close", true)
		close(f.shutdownRelease)
		f.step(t, "collectors", started+",parent gate,custody close,parent gate", true)
		f.finish(t)
	})
}

// beginSelfTestParent admits the original diagnostic parent through the
// owner's self-test service, as the durable parent does.
func (s *SettingsMutationIngress) beginSelfTestParent(operation string, cancel context.CancelFunc) bool {
	if s == nil {
		return false
	}
	return beginParent(s.selftest, operation, cancel)
}

// beginParent, finishParent and finishMarker reach the diagnostic parent of
// one self-test service; none of its operations fails.
func beginParent(v *selftestsvc.Service, operation string, cancel context.CancelFunc) bool {
	out, _ := v.BeginParent(context.Background(), selftestsvc.BeginParentCommand{OperationID: operation, Cancel: cancel})
	return out.Admitted
}

func finishParent(v *selftestsvc.Service, uncertain bool) {
	_, _ = v.FinishParent(context.Background(), selftestsvc.FinishParentCommand{Uncertain: uncertain})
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

// Historical read authority is revoked first, the lifetime is cancelled next
// and only then is stage admission closed.
func TestRuntimeCloseRevokesHistoryThenCancelsThenClosesStageAdmission(t *testing.T) {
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
	ledger := withLedger(&SettingsMutationIngress{}, nil)
	underLedgerGate(ledger, func() {
		ledger.staging().SetRun(selftestsvc.RunFixtureFor(context.Background(), ledger.selftest, "", "", func() { note("stage admission") }))
	})
	rt.chat().historyAuthority, rt.computer().mutations = authority, ledger.writeOwner
	if err := rt.Close(); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(seen, ","); got != "history live,stage admission cancelled" {
		t.Fatal("close order", got)
	}
}

// Chat admissions freeze only after the original parent's collectors are
// joined, and while the durable result store is still open.
func TestRuntimeCloseFreezesChatAfterTheCollectorsAndBeforeResults(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newCloseFixture(t)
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
		f.rt.chat().lifecycle, err = chatlifecycle.New(context.Background(), scope, chatlifecycle.Dependencies{Gate: admissions, Journal: &chatComputerJournal{}, Browser: physical, Results: memory, ResultBytesLimit: chatlifecycle.OutputBytesLimit, IntentDigests: intent.SHA256{}, Codec: chatcodec.Lifecycle{}})
		if err != nil {
			t.Fatal(err)
		}
		f.rt.chat().results = retained
		admissions.entered = func() {
			state := "open"
			if _, err := retained.Read(context.Background(), store.ResultRead{}); errors.Is(err, result.Unavailable) {
				state = "closed"
			}
			f.log.add("chat freeze, results " + state)
		}
		finishParent(viewMutations(f.rt.computer().mutations).selftest, false)
		close(f.ownerActive)
		f.stage.Release()
		f.start()
		synctest.Wait()
		close(f.shutdownRelease)
		synctest.Wait()
		if got := f.log.read(); strings.Contains(got, "chat freeze") {
			t.Fatal("chat froze before the collectors were joined", got)
		}
		f.finish(t)
		if got := f.log.read(); !strings.HasSuffix(got, ",chat freeze, results open") || strings.Count(got, "chat freeze") != 1 {
			t.Fatal("chat freeze order", got)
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

type closeFailingCustody struct{ closeLogCustody }

func (closeFailingCustody) Close() error { return errors.New("custody close unconfirmed") }

// A failed step never stops a later one: every owner of this fixture is still
// released, and their failures are joined in the order of the steps. The result
// store, the access store, the fresh session and the profile are not in it.
func TestRuntimeCloseRunsEveryStepAndJoinsTheFailuresInCloseOrder(t *testing.T) {
	connector, _, _, _, _ := connectorMutationFixture(t)
	connectorEndpointOf(t, connector).fail = true
	ledger := connector.mutations()
	underLedgerGate(ledger, func() {
		held := selftestsvc.RunFixtureFor(context.Background(), ledger.selftest, "", "", func() {})
		editRun(held, func(r *selftestsvc.RunFixture) { r.ScratchCustody = closeFailingCustody{} })
		ledger.staging().SetRun(held)
	})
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
	if _, err := retired(unsettled, context.Background()); err == nil {
		t.Fatal("retirement settled")
	}

	rt := &container{chats: chatOwners{lifecycle: unsettled, journal: &chatrepo.Repository{}, handoffRepo: &handoffrepo.Repository{}}, computers: computerOwners{mutations: ledger.writeOwner, ingress: connector.root, connector: connector.Connector, mutationStore: &mutationrepo.Repository{}}, tasks: taskOwners{codexRead: reader.run.task().codexRead}}
	closed := rt.Close()
	want := strings.Join([]string{
		"custody close unconfirmed",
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
	active := make(chan struct{})
	release := sync.OnceFunc(func() { close(active) })
	defer release()
	owner := stageinfra.Fixture{Active: active}.Owner()
	rt := &container{chats: chatOwners{conversations: chat.ingress, browser: exchange, journal: &chatrepo.Repository{}}, computers: computerOwners{ingress: computer, stageOwner: owner, connector: &Connector{}}}
	if methods, err := rt.Methods(); err != nil || len(methods) == 0 {
		t.Fatal("open runtime refused its methods", err)
	}
	first, second := make(chan error, 1), make(chan error, 1)
	go func() { first <- rt.Close() }()
	deadline := time.Now().Add(5 * time.Second)
	for !stageinfra.FixtureClosing(owner) {
		if time.Now().After(deadline) {
			t.Fatal("close did not reach the stage owner")
		}
		time.Sleep(time.Millisecond)
	}
	if methods, err := rt.Methods(); methods != nil || err == nil || err.Error() != "native_runtime_unavailable" {
		t.Fatal("closing runtime served its methods", err)
	}
	go func() { second <- rt.Close() }()
	select {
	case err := <-first:
		t.Fatal("close passed the held stage", err)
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

// retired returns the original proof only on success.
func retired(s *chatlifecycle.Service, ctx context.Context) (repo.CleanRetirement, error) {
	out, err := chatlifecycle.Retire(ctx, s)
	if err != nil {
		return nil, err
	}
	return out, nil
}
