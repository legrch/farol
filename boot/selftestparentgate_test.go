package boot

import (
	"context"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	selftestsvc "github.com/legrch/farol/modules/computer/app/services/selftest"

	processsvc "github.com/legrch/farol/modules/computer/app/services/process"
	"github.com/legrch/farol/modules/computer/domain/mutation"
)

func TestSelfTestParentGateExcludesConcurrentAndUnknown(t *testing.T) {
	gate := newTestParent()
	_, cancel := context.WithCancel(context.Background())
	defer cancel()
	if !beginParent(gate, "original", cancel) || beginParent(gate, "other", cancel) {
		t.Fatal("concurrent parent admitted")
	}
	finishParent(gate, true)
	if beginParent(gate, "other", cancel) {
		t.Fatal("unknown parent allowed another run")
	}
}

func TestSelfTestParentGateStopsAndJoinsOriginal(t *testing.T) {
	gate := newTestParent()
	ctx, cancel := context.WithCancel(context.Background())
	if !beginParent(gate, "original", cancel) {
		t.Fatal("parent refused")
	}
	stopParent(gate)
	select {
	case <-ctx.Done():
	case <-time.After(time.Second):
		t.Fatal("parent not cancelled")
	}
	joined := make(chan struct{})
	go func() { waitParent(gate); close(joined) }()
	select {
	case <-joined:
		t.Fatal("quit passed before parent finished")
	default:
	}
	finishParent(gate, true)
	select {
	case <-joined:
	case <-time.After(time.Second):
		t.Fatal("parent not joined")
	}
	if beginParent(gate, "other", cancel) {
		t.Fatal("closed admission reopened")
	}
}

func TestSelfTestParentGateAllowsNextAfterKnownResult(t *testing.T) {
	gate := newTestParent()
	_, cancel := context.WithCancel(context.Background())
	defer cancel()
	if !beginParent(gate, "original", cancel) {
		t.Fatal("first refused")
	}
	finishParent(gate, false)
	if !beginParent(gate, "other", cancel) {
		t.Fatal("settled parent blocked next")
	}
	finishParent(gate, false)
}

func TestSelfTestMarkerPermitPublishesTogetherWithGateRelease(t *testing.T) {
	gate := newTestParent()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if !beginParent(gate, "marker", cancel) {
		t.Fatal("marker refused")
	}
	entered, release := make(chan struct{}), make(chan struct{})
	finished := make(chan bool, 1)
	go func() { finished <- finishMarker(gate, ctx, func() { close(entered); <-release }) }()
	<-entered
	reserved := make(chan bool, 1)
	go func() { reserved <- beginParent(gate, "reservation", cancel) }()
	select {
	case <-reserved:
		t.Fatal("reservation crossed publication")
	default:
	}
	close(release)
	if !<-finished || !<-reserved {
		t.Fatal("reservation lost after publication")
	}
	finishParent(gate, false)
}

func TestSelfTestParentGateBlocksCleanRetirementUntilSettled(t *testing.T) {
	for _, mode := range []string{"active", "unknown", "settled"} {
		t.Run(mode, func(t *testing.T) {
			s, _, _, _, _ := connectorMutationFixture(t)
			_, cancel := context.WithCancel(context.Background())
			defer cancel()
			if !beginParent(s.mutations.selftest, "original", cancel) {
				t.Fatal("parent refused")
			}
			if mode != "active" {
				finishParent(s.mutations.selftest, mode == "unknown")
			}
			err := s.mutations.freezeForRetirement()
			if (err == nil) != (mode == "settled") {
				t.Fatal("incorrect retirement", mode, err)
			}
			if beginParent(s.mutations.selftest, "other", cancel) {
				t.Fatal("frozen parent admitted")
			}
			if mode == "active" {
				finishParent(s.mutations.selftest, true)
			}
		})
	}
}

func TestSelfTestCollectorJoinWaitsForOriginalOnly(t *testing.T) {
	ids, _ := selfTestIDsV1("00000000-0000-4000-8000-000000000001")
	known, unrelated := make(chan struct{}), make(chan struct{})
	ledger := withLedger(&SettingsMutationIngress{}, map[string]*settingsMutationOperation{
		ids.quick:   {process: processsvc.Fixture{CollectionDone: known}.Attempt()},
		"unrelated": {process: processsvc.Fixture{CollectionDone: unrelated}.Attempt()},
	})
	_, cancel := context.WithCancel(context.Background())
	defer cancel()
	if !beginParent(ledger.selftest, ids.run, cancel) {
		t.Fatal("parent refused")
	}
	finishParent(ledger.selftest, true)
	joined := make(chan struct{})
	go func() { ledger.waitSelfTestCollectors(); close(joined) }()
	select {
	case <-joined:
		t.Fatal("collector not joined")
	default:
	}
	close(known)
	select {
	case <-joined:
	case <-time.After(time.Second):
		t.Fatal("unrelated collector blocked join")
	}
	close(unrelated)
}

func TestSelfTestCollectorJoinWaitsForVersionTwo(t *testing.T) {
	ids, _ := selfTestIDsV2("00000000-0000-4000-8000-000000000001")
	done := make(chan struct{})
	ledger := withLedger(&SettingsMutationIngress{}, map[string]*settingsMutationOperation{
		ids.cancel: {process: processsvc.Fixture{CollectionDone: done}.Attempt()},
	})
	_, cancel := context.WithCancel(context.Background())
	defer cancel()
	if !beginParent(ledger.selftest, ids.run, cancel) {
		t.Fatal("parent refused")
	}
	finishParent(ledger.selftest, true)
	joined := make(chan struct{})
	go func() { ledger.waitSelfTestCollectors(); close(joined) }()
	select {
	case <-joined:
		t.Fatal("version two collector not joined")
	default:
	}
	close(done)
	select {
	case <-joined:
	case <-time.After(time.Second):
		t.Fatal("settled version two collector not joined")
	}
}

func TestSelfTestParentAndRecoveryExcludeEachOther(t *testing.T) {
	s, _, _, _, _ := connectorMutationFixture(t)
	ledger := s.mutations
	_, cancel := context.WithCancel(context.Background())
	defer cancel()
	ledger.fixture().Gate().Lock()
	ledger.fixture().State().Reserved = true
	ledger.fixture().Gate().Unlock()
	if ledger.beginSelfTestParent("original", cancel) {
		t.Fatal("parent crossed recovery reservation")
	}
	ledger.fixture().Gate().Lock()
	ledger.fixture().State().Reserved = false
	ledger.fixture().Gate().Unlock()
	if !ledger.beginSelfTestParent("original", cancel) {
		t.Fatal("parent refused")
	}
	ledger.fixture().Gate().Lock()
	disposition := string(ledger.fixture().Disposition(false))
	ledger.fixture().Gate().Unlock()
	if disposition != "pending_operation" {
		t.Fatal("recovery missed active parent", disposition)
	}
	finishParent(ledger.selftest, true)
	ledger.fixture().Gate().Lock()
	disposition = string(ledger.fixture().Disposition(false))
	ledger.fixture().Gate().Unlock()
	if disposition != "operation_unknown" {
		t.Fatal("recovery missed unknown parent", disposition)
	}
}

// Runtime Close cancels the original parent, waits for it, and then joins the
// collectors of that parent's own shell children before closing the journal.
// Pinned as it is today, before the move: only the version one and two
// children are joined. A version three or four parent, which is what the
// factory selects, is not (suspected defect B-P9-JOIN, left for its own fix).
func TestRuntimeCloseJoinsSelfTestCollectorsAsToday(t *testing.T) {
	const run = "00000000-0000-4000-8000-000000000001"
	v1, _ := selfTestIDsV1(run)
	v2, _ := selfTestIDsV2(run)
	v3, _ := selfTestIDsV3(run)
	v4, _ := selfTestIDsV4(run)
	for _, scenario := range []struct {
		name, child string
		joined      bool
	}{
		{"version one quick", v1.quick, true},
		{"version two cancel", v2.cancel, true},
		{"version three cancel", v3.cancel, false},
		{"version four quick", v4.quick, false},
		{"foreign operation", "00000000-0000-4000-8000-000000000009-st2-quick", false},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				done := make(chan struct{})
				ledger := withLedger(&SettingsMutationIngress{}, map[string]*settingsMutationOperation{
					scenario.child: {process: processsvc.Fixture{CollectionDone: done}.Attempt()},
				})
				parent, cancel := context.WithCancel(context.Background())
				defer cancel()
				if !ledger.beginSelfTestParent(run, cancel) {
					t.Fatal("parent refused")
				}
				rt := &NativeRuntime{mutations: ledger}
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
						t.Fatal("close now joins this collector: B-P9-JOIN changed, update this pin with its fix")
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
func (c closeLogCustody) Close() error                           { c.log.add("custody close"); return nil }

// Runtime Close runs the self-test phases in one order: close stage admission
// and cancel the run, stop the parent, close the stage owner, join the stage,
// wait for the parent, close the run's custody and, after the connector,
// join the parent's collectors. Pinned before the self-test state leaves boot.
func TestRuntimeCloseRunsSelfTestPhasesInOrder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const run = "00000000-0000-4000-8000-000000000001"
		ids, _ := selfTestIDsV2(run)
		log := &closeLog{}
		collector, stageDone, ownerActive := make(chan struct{}), make(chan struct{}), make(chan struct{})
		ledger := withLedger(&SettingsMutationIngress{}, map[string]*settingsMutationOperation{
			ids.quick: {process: processsvc.Fixture{CollectionDone: collector}.Attempt()},
		})
		if !ledger.beginSelfTestParent(run, func() { log.add("parent cancel") }) {
			t.Fatal("parent refused")
		}
		owner := &computerStageOwner{active: ownerActive}
		underLedgerGate(ledger, func() {
			f := ledger.staging()
			f.SetStagePending(true)
			f.SetStageDone(stageDone)
			held := selftestsvc.RunFixtureFor(context.Background(), ledger.selftest, "", "", func() { log.add("run cancel") })
			editRun(held, func(f *selftestsvc.RunFixture) { f.ScratchCustody = closeLogCustody{log: log} })
			f.SetRun(held)
		})
		rt := &NativeRuntime{mutations: ledger, stageOwner: owner}
		closed := make(chan error, 1)
		go func() { closed <- rt.Close() }()
		step := func(name, want string) {
			t.Helper()
			synctest.Wait()
			if got := log.read(); got != want {
				t.Fatalf("%s: phases %q, want %q", name, got, want)
			}
			select {
			case err := <-closed:
				t.Fatal(name, ": close returned early", err)
			default:
			}
		}
		step("stage owner", "run cancel,parent cancel")
		ledger.fixture().Gate().Lock()
		closing := ledger.staging().StageClosed()
		ledger.fixture().Gate().Unlock()
		owner.mu.Lock()
		ownerClosing := owner.closed
		owner.mu.Unlock()
		if !closing || !ownerClosing {
			t.Fatal("admission or stage owner not closed first", closing, ownerClosing)
		}
		close(ownerActive)
		step("stage join", "run cancel,parent cancel")
		close(stageDone)
		step("parent wait", "run cancel,parent cancel")
		finishParent(ledger.selftest, true)
		step("collectors", "run cancel,parent cancel,custody close")
		close(collector)
		synctest.Wait()
		select {
		case err := <-closed:
			if err != nil {
				t.Fatal(err)
			}
		default:
			t.Fatal("close did not return after the collectors")
		}
	})
}

// newTestParent is the self-test service of a fresh ledger owner, whose
// parent the durable owner tests drive.
func newTestParent() *selftestsvc.Service {
	return withLedger(&SettingsMutationIngress{}, nil).selftest
}

// stopParent, waitParent and freezeParent drive a service's diagnostic
// parent; none of its operations fails.
func stopParent(v *selftestsvc.Service) {
	_, _ = v.StopParent(context.Background(), selftestsvc.StopParentCommand{})
}

func waitParent(v *selftestsvc.Service) {
	_, _ = v.WaitParent(context.Background(), selftestsvc.WaitParentCommand{})
}

func freezeParent(v *selftestsvc.Service) bool {
	out, _ := v.FreezeParent(context.Background(), selftestsvc.FreezeParentCommand{})
	return out.Busy
}
