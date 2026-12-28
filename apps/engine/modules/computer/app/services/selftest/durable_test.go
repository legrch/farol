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
	"github.com/legrch/farol/apps/engine/modules/computer/domain/selftest"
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
var v1IDs, _ = DeriveIDs(original, 1, validID)

// execution is a new durable parent of h's service over repo, running owner
// at version one.
func (h *harness) execution(t *testing.T, repo repoport.SelfTestRepository, preflight func(context.Context) error, owner PlanOwner, budget time.Duration) *Execution {
	t.Helper()
	out, err := h.v.NewExecution(context.Background(), NewExecutionCommand{Binding: testBinding(1), Repository: repo, Preflight: preflight, Owner: owner, Version: 1, Origin: "origin", Budget: budget})
	if err != nil {
		t.Fatal(err)
	}
	return out.Execution
}

func (h *harness) parent() string { return h.v.s.Parent() }
func (h *harness) stopParent()    { _, _ = h.v.StopParent(context.Background(), StopParentCommand{}) }
func (h *harness) waitParent()    { _, _ = h.v.WaitParent(context.Background(), WaitParentCommand{}) }

func TestMarkerLivePermitNeverComesFromRestoredMarker(t *testing.T) {
	h := newHarness(t, context.Background())
	marker, _ := mutation.RestoreSelfTestMarker(testBinding(1), mutation.SelfTestMarkerSelected)
	store := &durableStore{marker: marker}
	x := h.execution(t, nil, passing, nil, 0)
	if x.AdmitMarker(context.Background(), store) || x.HasLiveMarker() || store.markerAdmissions != 1 {
		t.Fatal("restored marker granted a permit")
	}
	if x.AdmitMarker(context.Background(), store) || store.markerAdmissions != 1 {
		t.Fatal("unknown marker retried")
	}
	if h.parent() != "operation_unknown" {
		t.Fatal("unconfirmed marker not fenced", h.parent())
	}
}

func TestMarkerAdmittedPublishesOnePermitAndReleasesTheParent(t *testing.T) {
	h := newHarness(t, context.Background())
	store := &durableStore{}
	x := h.execution(t, nil, passing, nil, 0)
	if !x.AdmitMarker(context.Background(), store) || !x.HasLiveMarker() || store.markerAdmissions != 1 || h.parent() != "settled" {
		t.Fatal("marker not admitted", h.parent())
	}
	if x.AdmitMarker(context.Background(), store) || store.markerAdmissions != 1 {
		t.Fatal("marker admitted twice")
	}
	var missing *Execution
	if missing.AdmitMarker(context.Background(), store) || missing.HasLiveMarker() {
		t.Fatal("missing execution admitted a marker")
	}
}

func TestMarkerPostWriteRefusalDoesNotPublishPermit(t *testing.T) {
	h := newHarness(t, context.Background())
	store := &durableStore{}
	calls := 0
	x := h.execution(t, nil, func(context.Context) error {
		calls++
		if calls > 1 {
			return errors.New("slot changed")
		}
		return nil
	}, nil, 0)
	if x.AdmitMarker(context.Background(), store) || x.HasLiveMarker() || store.markerAdmissions != 1 {
		t.Fatal("unconfirmed marker granted a permit")
	}
	if x.AdmitMarker(context.Background(), store) || store.markerAdmissions != 1 {
		t.Fatal("unconfirmed marker repeated")
	}
}

func TestMarkerShutdownJoinsOriginalWrite(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, context.Background())
		store := &blockingStore{durableStore: &durableStore{}, entered: make(chan struct{}), release: make(chan struct{})}
		x := h.execution(t, nil, func(ctx context.Context) error { return ctx.Err() }, nil, 0)
		result := make(chan bool, 1)
		go func() { result <- x.AdmitMarker(context.Background(), store) }()
		<-store.entered
		h.stopParent()
		joined := make(chan struct{})
		go func() { h.waitParent(); close(joined) }()
		synctest.Wait()
		select {
		case <-joined:
			t.Fatal("shutdown passed in-flight marker")
		default:
		}
		close(store.release)
		if <-result || x.HasLiveMarker() {
			t.Fatal("cancelled write granted permit")
		}
		<-joined
		if h.parent() != "operation_unknown" {
			t.Fatal("lost marker not fenced")
		}
	})
}

func TestReservationPostWriteRefusalDoesNotPublishPermit(t *testing.T) {
	h := newHarness(t, context.Background())
	store, owner := &durableStore{}, &plannedOwner{ids: v1IDs}
	calls := 0
	x := h.execution(t, store, func(context.Context) error {
		calls++
		if calls > 1 {
			return errors.New("slot changed")
		}
		return nil
	}, owner, 0)
	if x.ReserveForStart(context.Background()) || store.admits != 1 {
		t.Fatal("unconfirmed reservation granted")
	}
	if out := x.ExecuteReserved(context.Background()); out.Status != "unknown" || len(owner.calls) != 0 {
		t.Fatal("unconfirmed reservation executed", out)
	}
}

func TestReservationIsDurableOneShotAndNeverRecoveredAsPermit(t *testing.T) {
	for _, mode := range []string{"new", "existing", "lost"} {
		t.Run(mode, func(t *testing.T) {
			h := newHarness(t, context.Background())
			store := &durableStore{}
			if mode == "existing" {
				var err error
				store.record, err = mutation.RestoreSelfTest(testBinding(1), mutation.Prepared, nil)
				if err != nil {
					t.Fatal(err)
				}
			}
			if mode == "lost" {
				store.admitErr = errors.New("lost acknowledgement")
			}
			owner := &plannedOwner{ids: v1IDs}
			x := h.execution(t, store, passing, owner, 0)
			admitted := x.ReserveForStart(context.Background())
			if admitted != (mode == "new") || store.admits != 1 || x.ReserveForStart(context.Background()) {
				t.Fatal("reservation repeated or fabricated", mode, admitted)
			}
			out := x.ExecuteReserved(context.Background())
			h.waitParent()
			if mode == "new" {
				if out.Status != "partial" || len(owner.calls) != 7 || store.saves != 1 || h.parent() != "settled" {
					t.Fatal("reserved run did not execute", out)
				}
			} else if out.Status != "unknown" || len(owner.calls) != 0 || store.saves != 0 || h.parent() != "operation_unknown" {
				t.Fatal("existing or unknown reservation dispatched", mode, out)
			}
			_ = x.ExecuteReserved(context.Background())
			_ = x.Execute(context.Background())
			if store.admits != 1 || mode == "new" && len(owner.calls) != 7 || mode != "new" && len(owner.calls) != 0 {
				t.Fatal("attempt replayed", mode)
			}
		})
	}
}

func TestStartWithoutReservationNeverAcquiresPermitLater(t *testing.T) {
	h := newHarness(t, context.Background())
	store, owner := &durableStore{}, &plannedOwner{ids: v1IDs}
	x := h.execution(t, store, passing, owner, 0)
	if out := x.ExecuteReserved(context.Background()); out.Status != "unknown" {
		t.Fatal("unreserved run did not refuse", out)
	}
	if x.ReserveForStart(context.Background()) || store.admits != 0 || len(owner.calls) != 0 {
		t.Fatal("unreserved attempt acquired a later permit")
	}
}

func TestReservationJoinsShutdownWithoutExecuting(t *testing.T) {
	h := newHarness(t, context.Background())
	store, owner := &durableStore{}, &plannedOwner{ids: v1IDs}
	x := h.execution(t, store, passing, owner, 0)
	if !x.ReserveForStart(context.Background()) || h.parent() != "pending_operation" {
		t.Fatal("reservation did not retain gate")
	}
	h.stopParent()
	h.waitParent()
	if h.parent() != "operation_unknown" || len(owner.calls) != 0 || store.saves != 0 {
		t.Fatal("shutdown erased or dispatched reservation")
	}
	if out := x.ExecuteReserved(context.Background()); out.Status != "unknown" || len(owner.calls) != 0 {
		t.Fatal("shutdown reservation replayed", out)
	}
}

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

func TestReservationPreflightFailureDoesNotPoisonGate(t *testing.T) {
	h := newHarness(t, context.Background())
	store := &durableStore{}
	x := h.execution(t, store, func(context.Context) error { return errors.New("unavailable") }, &plannedOwner{ids: v1IDs}, 0)
	if x.ReserveForStart(context.Background()) {
		t.Fatal("failed preflight admitted")
	}
	h.waitParent()
	if h.parent() != "settled" || store.admits != 0 {
		t.Fatal("pre-admission refusal poisoned gate")
	}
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
	if out, err := h.v.NewExecution(context.Background(), NewExecutionCommand{Binding: testBinding(1)}); out != nil || !errors.Is(err, ErrUnavailable) {
		t.Fatal("execution without a Gate", err)
	}
}

// reserveAt reserves a new execution with budget and returns it, its
// blocking plan owner and its store.
func reserveAt(t *testing.T, h *harness, budget time.Duration) (*Execution, *blockingOwner) {
	t.Helper()
	owner := &blockingOwner{plannedOwner: &plannedOwner{ids: v1IDs}, entered: make(chan struct{}), release: make(chan struct{})}
	x := h.execution(t, &durableStore{}, passing, owner, budget)
	if !x.ReserveForStart(context.Background()) {
		t.Fatal("reservation refused")
	}
	return x, owner
}

// The reservation holds the parent for exactly its budget, capped at 30 s,
// then fences it unknown without executing.
func TestReservationExpiresAtExactlyItsBudget(t *testing.T) {
	for _, c := range []struct {
		name           string
		budget, expiry time.Duration
	}{
		{"unset", 0, 30 * time.Second},
		{"negative", -time.Second, 30 * time.Second},
		{"over the cap", 31 * time.Second, 30 * time.Second},
		{"at the cap", 30 * time.Second, 30 * time.Second},
		{"smaller", 5 * time.Second, 5 * time.Second},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newHarness(t, context.Background())
				x, owner := reserveAt(t, h, c.budget)
				time.Sleep(c.expiry - time.Nanosecond)
				synctest.Wait()
				if h.parent() != "pending_operation" {
					t.Fatal("reservation expired early", h.parent())
				}
				time.Sleep(time.Nanosecond)
				synctest.Wait()
				if h.parent() != "operation_unknown" {
					t.Fatal("reservation outlived its budget", h.parent())
				}
				if out := x.ExecuteReserved(context.Background()); out.Status != "unknown" || len(owner.calls) != 0 {
					t.Fatal("expired reservation replayed", out)
				}
			})
		})
	}
}

// Starting the reserved run stops the budget: the run is not cancelled when
// the budget would have elapsed.
func TestReservedRunStopsTheBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, context.Background())
		x, owner := reserveAt(t, h, 0)
		done := make(chan selftest.Report, 1)
		go func() { done <- x.ExecuteReserved(context.Background()) }()
		<-owner.entered
		time.Sleep(time.Minute)
		synctest.Wait()
		if h.parent() != "pending_operation" {
			t.Fatal("the budget ended the running parent", h.parent())
		}
		close(owner.release)
		if out := <-done; out.Status != "partial" || len(owner.calls) != 7 || h.parent() != "settled" {
			t.Fatal("the budget cancelled the reserved run", out, owner.calls, h.parent())
		}
	})
}

// A second reserved run while the original runs is unknown at once: it
// neither reads nor writes the durable parent nor runs a step.
func TestExecuteReservedRunsOnceWhileRunning(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, context.Background())
		owner := &blockingOwner{plannedOwner: &plannedOwner{ids: v1IDs}, entered: make(chan struct{}), release: make(chan struct{})}
		store := &durableStore{}
		x := h.execution(t, store, passing, owner, 0)
		if !x.ReserveForStart(context.Background()) {
			t.Fatal("reservation refused")
		}
		done := make(chan selftest.Report, 1)
		go func() { done <- x.ExecuteReserved(context.Background()) }()
		<-owner.entered
		if out := x.ExecuteReserved(context.Background()); out.Status != "unknown" || len(out.Steps) != 0 {
			t.Fatal("second reserved run", out)
		}
		store.mu.Lock()
		loads, saves := store.loads, store.saves
		store.mu.Unlock()
		if loads != 1 || saves != 0 {
			t.Fatal("second reserved run touched the durable parent", loads, saves)
		}
		close(owner.release)
		if out := <-done; out.Status != "partial" || store.saves != 1 || len(owner.calls) != 7 {
			t.Fatal("original reserved run", out, store.saves)
		}
	})
}
