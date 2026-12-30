package selftest

import (
	"context"
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	testplan "github.com/legrch/farol/apps/engine/modules/computer/domain/plan"
)

// durableStore is a self-test and marker repository in memory.
type durableStore struct {
	mu                   sync.Mutex
	record               *mutation.SelfTestState
	admits, saves, loads int
	admitErr, saveErr    error
	marker               *mutation.SelfTestMarker
	markerAdmissions     int
}

func (s *durableStore) AdmitSelfTestMarker(_ context.Context, marker *mutation.SelfTestMarker) (repoport.SelfTestMarkerAdmission, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.markerAdmissions++
	if s.marker != nil {
		return repoport.SelfTestMarkerAdmission{Status: repoport.MutationExisting, Record: s.marker}, nil
	}
	s.marker = marker
	return repoport.SelfTestMarkerAdmission{Status: repoport.MutationAdmitted, Record: marker}, nil
}

func (s *durableStore) LoadSelfTestMarker(context.Context, mutation.SelfTestBinding) (*mutation.SelfTestMarker, error) {
	return s.marker, nil
}

func (s *durableStore) AdmitSelfTest(_ context.Context, v *mutation.SelfTestState) (repoport.SelfTestAdmission, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.admits++
	if s.admitErr != nil {
		return repoport.SelfTestAdmission{}, s.admitErr
	}
	if s.record != nil {
		return repoport.SelfTestAdmission{Status: repoport.MutationExisting, Record: s.record}, nil
	}
	s.record = v
	return repoport.SelfTestAdmission{Status: repoport.MutationAdmitted, Record: v}, nil
}

func (s *durableStore) LoadSelfTest(context.Context, mutation.SelfTestBinding) (*mutation.SelfTestState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loads++
	return s.record, nil
}

func (s *durableStore) SaveSelfTest(_ context.Context, v *mutation.SelfTestState) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.saves++
	if s.saveErr != nil {
		return s.saveErr
	}
	s.record = v
	return nil
}

// blockingStore blocks its first admission, marker or parent, until release.
type blockingStore struct {
	*durableStore
	entered, release chan struct{}
}

func (s *blockingStore) AdmitSelfTestMarker(ctx context.Context, marker *mutation.SelfTestMarker) (repoport.SelfTestMarkerAdmission, error) {
	close(s.entered)
	<-s.release
	return s.durableStore.AdmitSelfTestMarker(ctx, marker)
}

func (s *blockingStore) AdmitSelfTest(ctx context.Context, v *mutation.SelfTestState) (repoport.SelfTestAdmission, error) {
	close(s.entered)
	<-s.release
	return s.durableStore.AdmitSelfTest(ctx, v)
}

func testBinding(version uint8) mutation.SelfTestBinding {
	return mutation.SelfTestBinding{Identity: mutation.Identity{Scope: mutation.ScopeOwnerSettings, OperationID: original, OwnerID: "owner", ProfileID: "profile", ComputerID: "computer"}, WorkspaceID: "work", ComputerGeneration: 7, Version: version}
}

func passing(context.Context) error { return nil }

// v1IDs are the version one IDs of original.
var v1IDs, _ = testplan.DeriveIDs(original, 1, validID)

// execution is a new durable parent of h's service over repo, running owner
// at version one.
func (h *harness) execution(t *testing.T, repo repoport.SelfTestRepository, preflight func(context.Context) error, owner PlanOwner, budget time.Duration) *Execution {
	t.Helper()
	out, err := h.v.newExecution(durableParent{binding: testBinding(1), repository: repo, preflight: preflight, owner: owner, version: 1, origin: "origin", budget: budget})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func (h *harness) parent() string { return h.v.s.Parent() }

func (h *harness) stopParent() { _, _ = h.v.StopParent(context.Background(), StopParentCommand{}) }

func (h *harness) waitParent() { _, _ = h.v.WaitParent(context.Background(), WaitParentCommand{}) }

func TestShutdownWaitsForOriginalReservationIO(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, context.Background())
		store := &blockingStore{durableStore: &durableStore{}, entered: make(chan struct{}), release: make(chan struct{})}
		owner := &plannedOwner{ids: v1IDs}
		x := h.execution(t, store, passing, owner, 0)
		reserved := make(chan bool, 1)
		go func() { reserved <- x.ReserveForStart(context.Background()) }()
		<-store.entered
		h.stopParent()
		joined := make(chan struct{})
		go func() { h.waitParent(); close(joined) }()
		synctest.Wait()
		select {
		case <-joined:
			t.Fatal("shutdown crossed pending reservation")
		default:
		}
		close(store.release)
		if <-reserved {
			t.Fatal("cancelled admission granted permit")
		}
		<-joined
		if h.parent() != "operation_unknown" || len(owner.calls) != 0 {
			t.Fatal("reservation outcome erased or executed")
		}
	})
}

func TestDurableAdmissionPrecedesEveryChildAndNeverReplays(t *testing.T) {
	for _, mode := range []string{"success", "existing prepared", "existing failed", "admission lost", "save lost", "preflight refused"} {
		t.Run(mode, func(t *testing.T) {
			h := newHarness(t, context.Background())
			store, owner := &durableStore{}, &plannedOwner{ids: v1IDs}
			if mode == "existing prepared" {
				store.record, _ = mutation.RestoreSelfTest(testBinding(1), mutation.Prepared, nil)
			}
			if mode == "existing failed" {
				var err error
				store.record, err = mutation.RestoreSelfTest(testBinding(1), mutation.Failed, &mutation.SelfTestResult{Status: "failed", Steps: []mutation.SelfTestStep{{Name: "scratch", Status: "fail", Operation: original}}})
				if err != nil {
					t.Fatal(err)
				}
			}
			if mode == "admission lost" {
				store.admitErr = errors.New("lost")
			}
			if mode == "save lost" {
				store.saveErr = errors.New("lost")
			}
			preflight := func(context.Context) error {
				if mode == "preflight refused" {
					return errors.New("refused")
				}
				return nil
			}
			x := h.execution(t, store, preflight, owner, 0)
			out := x.Execute(context.Background())
			switch mode {
			case "success":
				if out.Status != "partial" || len(owner.calls) != 7 || store.saves != 1 || store.record.Phase() != mutation.Completed || h.parent() != "settled" {
					t.Fatal(out, owner.calls, store.saves)
				}
			case "existing failed":
				if out.Status != "fail" || len(out.Steps) != 1 || len(owner.calls) != 0 || h.parent() != "settled" {
					t.Fatal("terminal parent not observed", out)
				}
			case "preflight refused":
				if out.Status != "unknown" || h.parent() != "settled" {
					t.Fatal("refusal before admission", out, h.parent())
				}
			default:
				if out.Status != "unknown" || h.parent() != "operation_unknown" {
					t.Fatal("unconfirmed success", out, h.parent())
				}
			}
			if mode == "save lost" && (len(owner.calls) != 7 || store.saves != 1 || store.record.Phase() != mutation.Prepared) {
				t.Fatal("lost save rewritten")
			}
			if mode != "success" && mode != "save lost" && len(owner.calls) != 0 {
				t.Fatal("children dispatched without admission")
			}
			before, admits := len(owner.calls), store.admits
			again := x.Execute(context.Background())
			if len(owner.calls) != before || store.admits != admits || again.Status != out.Status {
				t.Fatal("repeat executed", again)
			}
		})
	}
}

func TestDurableFailedSaveKeepsAKnownFailureUncertain(t *testing.T) {
	h := newHarness(t, context.Background())
	store, owner := &durableStore{saveErr: errors.New("lost")}, &plannedOwner{ids: v1IDs, failAt: "scratch", status: "fail"}
	out := h.execution(t, store, passing, owner, 0).Execute(context.Background())
	if out.Status != "unknown" || store.saves != 1 || store.record.Phase() != mutation.Prepared || h.parent() != "operation_unknown" {
		t.Fatal("lost save of a failure settled the parent", out, store.saves, h.parent())
	}
}

func TestDurableLostParentAdmissionFencesAnotherRun(t *testing.T) {
	h := newHarness(t, context.Background())
	store, owner := &durableStore{admitErr: errors.New("lost admission")}, &plannedOwner{ids: v1IDs}
	if out := h.execution(t, store, passing, owner, 0).Execute(context.Background()); out.Status != "unknown" || store.admits != 1 || len(owner.calls) != 0 {
		t.Fatal("lost admission", out)
	}
	store.admitErr = nil
	if out := h.execution(t, store, passing, owner, 0).Execute(context.Background()); out.Status != "unknown" || store.admits != 1 || len(owner.calls) != 0 {
		t.Fatal("unknown allowed new admission", out)
	}
}

func TestDurableRefusesWithoutItsDependencies(t *testing.T) {
	h := newHarness(t, context.Background())
	store, owner := &durableStore{}, &plannedOwner{ids: v1IDs}
	for name, x := range map[string]*Execution{
		"repository": h.execution(t, nil, passing, owner, 0),
		"preflight":  h.execution(t, store, nil, owner, 0),
		"plan":       h.execution(t, store, passing, nil, 0),
		"missing":    nil,
	} {
		if out := x.Execute(context.Background()); out.Status != "unknown" {
			t.Fatal("executed without", name)
		}
		if x.ReserveForStart(context.Background()) {
			t.Fatal("reserved without", name)
		}
		if out := x.ExecuteReserved(context.Background()); out.Status != "unknown" {
			t.Fatal("reserved run without", name)
		}
	}
	if store.admits != 0 || len(owner.calls) != 0 || h.parent() != "settled" {
		t.Fatal("a refused execution had an effect")
	}
	if (*Execution)(nil).Binding() != (mutation.SelfTestBinding{}) || h.execution(t, store, passing, owner, 0).Binding() != testBinding(1) {
		t.Fatal("binding misreported")
	}
}

func TestNewExecutionRefusesWithoutAGate(t *testing.T) {
	h := newHarness(t, context.Background())
	h.v.gate = func() Gate { return nil }
	if out, err := h.v.newExecution(durableParent{binding: testBinding(1)}); out != nil || !errors.Is(err, ErrUnavailable) {
		t.Fatal("execution without a Gate", err)
	}
}
