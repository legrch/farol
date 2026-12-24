package computerroot_test

import (
	"context"
	"testing"
	"time"

	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	selftestsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/selftest"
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
			if !beginParent(s.mutations().selftest, "original", cancel) {
				t.Fatal("parent refused")
			}
			if mode != "active" {
				finishParent(s.mutations().selftest, mode == "unknown")
			}
			err := s.mutations().freezeForRetirement()
			if (err == nil) != (mode == "settled") {
				t.Fatal("incorrect retirement", mode, err)
			}
			if beginParent(s.mutations().selftest, "other", cancel) {
				t.Fatal("frozen parent admitted")
			}
			if mode == "active" {
				finishParent(s.mutations().selftest, true)
			}
		})
	}
}

func TestSelfTestCollectorJoinWaitsForOriginalOnly(t *testing.T) {
	ids, _ := selfTestIDsV1("00000000-0000-4000-8000-000000000001")
	known, unrelated := make(chan struct{}), make(chan struct{})
	ledger := withLedger(&SettingsMutationIngress{}, map[string]*settingsMutationOperation{
		ids.Quick:   {Process: processsvc.Fixture{CollectionDone: known}.Attempt()},
		"unrelated": {Process: processsvc.Fixture{CollectionDone: unrelated}.Attempt()},
	})
	_, cancel := context.WithCancel(context.Background())
	defer cancel()
	if !beginParent(ledger.selftest, ids.Run, cancel) {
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
		ids.Cancel: {Process: processsvc.Fixture{CollectionDone: done}.Attempt()},
	})
	_, cancel := context.WithCancel(context.Background())
	defer cancel()
	if !beginParent(ledger.selftest, ids.Run, cancel) {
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
	ledger := s.mutations()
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

func finishMarker(v *selftestsvc.Service, ctx context.Context, publish func()) bool {
	out, _ := v.FinishMarker(ctx, selftestsvc.FinishMarkerCommand{Publish: publish})
	return out.Published
}
