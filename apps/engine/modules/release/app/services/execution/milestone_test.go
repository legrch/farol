package execution

import (
	"context"
	"errors"
	"fmt"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/release/app/services/recovery"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"reflect"
	"strings"
	"sync"
	"testing"
)

// Symbolic application composition only. These ports provide no native image,
// parser/provenance, journal durability, lease, Quit, child Wait or startup proof.
type milestoneRuntime struct {
	*runtimeFixture
	revision int
}

func milestoneFixture(action string, closed bool) (release.HelperRequest, *milestoneRuntime) {
	r := requestFixture(action)
	r.Home = "/symbolic-home"
	r.OperationID = strings.Repeat("1", 32)
	if !closed {
		r.Predecessor = nil
		r.LeaseIdentity = nil
	}
	return r, &milestoneRuntime{runtimeFixture: newRuntime(r), revision: 1}
}
func (r *milestoneRuntime) ReadJournal(context.Context) (v *release.JournalView, err error) {
	err = r.call("observe-journal", func() error {
		v = &release.JournalView{Revision: fmt.Sprint(r.revision)}
		if r.phase != "" {
			v.Value = &release.Journal{Operation: expectedOperation(r.request), Phase: r.phase}
		}
		return nil
	})
	return
}
func (r *milestoneRuntime) Prepare(ctx context.Context) error {
	if err := r.runtimeFixture.Prepare(ctx); err != nil {
		return err
	}
	r.revision++
	return nil
}
func (r *milestoneRuntime) WritePhase(ctx context.Context, phase string) error {
	if err := r.runtimeFixture.WritePhase(ctx, phase); err != nil {
		return err
	}
	r.revision++
	return nil
}
func requireNoEffect(t *testing.T, r *milestoneRuntime) {
	t.Helper()
	for _, s := range r.trace {
		if s == "prepare" || s == "reject" || strings.HasPrefix(s, "write:") || strings.HasPrefix(s, "exchange:") || strings.HasPrefix(s, "rename:") || strings.HasPrefix(s, "launch") || s == "capture" {
			t.Fatal("readiness consumed an effect", r.trace)
		}
	}
}
func requireExecutionCode(t *testing.T, err error, code string, unknown bool) {
	t.Helper()
	var failure *Failure
	if !errors.As(err, &failure) || failure.Code != code || failure.Uncertain != unknown {
		t.Fatalf("want %s uncertain=%v got %#v", code, unknown, err)
	}
}
func indexTrace(t *testing.T, trace []string, want string) int {
	t.Helper()
	for i, s := range trace {
		if s == want {
			return i
		}
	}
	t.Fatal("missing trace", want, trace)
	return -1
}

type milestoneLaunch struct {
	runtime *milestoneRuntime
	err     error
	self    release.HelperSelfIdentity
}

func newMilestoneLaunch(_ release.HelperRequest, r *milestoneRuntime) *milestoneLaunch {
	return &milestoneLaunch{runtime: r, self: release.HelperSelfIdentity{PID: 4321, ProcessStart: "symbolic helper birth"}}
}
func (l *milestoneLaunch) SelfIdentity(context.Context) (release.HelperSelfIdentity, error) {
	err := l.runtime.call("self", func() error { return nil })
	return l.self, err
}
func (l *milestoneLaunch) LaunchTarget(_ context.Context, self release.HelperSelfIdentity) error {
	return l.runtime.call("launch", func() error {
		if l.runtime.phase != "launch_requested" || self != l.self {
			return errors.New("launch before durable correlation")
		}
		return l.err
	})
}

func (l *milestoneLaunch) LaunchPrevious(context.Context) error {
	return l.runtime.call("launch-previous", func() error {
		if l.runtime.phase != "rollback_launch_requested" || l.runtime.trees[client.EntryApp].build != l.runtime.request.Source {
			return errors.New("source not restored before launch")
		}
		return l.err
	})
}

func TestHelperMilestoneApplyThroughDurableLaunch(t *testing.T) {
	for _, location := range []string{"legacy", "shared"} {
		t.Run(location, func(t *testing.T) {
			request, r := milestoneFixture("apply", true)
			request.InstallLocation = &location
			request.Relaunch = true
			r.request = captureRequest(request)
			milestone, err := testMilestone(context.Background(), request)
			if err != nil {
				t.Fatal(err)
			}
			ready, err := milestone.Inspect(context.Background(), r)
			if err != nil {
				t.Fatal(err)
			}
			requireNoEffect(t, r)
			launch := newMilestoneLaunch(request, r)
			result, err := milestone.Execute(context.Background(), r, ready, launch)
			if err != nil || result == nil || *result != (Result{Phase: "completed"}) {
				t.Fatal(result, err)
			}
			for _, pair := range [][2]string{{"prepare", "exchange:0:1"}, {"exchange:0:1", "rename:1:2"}, {"write:new_installed", "write:verified"}, {"write:verified", "write:launch_requested"}, {"write:launch_requested", "self"}, {"self", "launch"}, {"launch", "write:completed"}} {
				if indexTrace(t, r.trace, pair[0]) >= indexTrace(t, r.trace, pair[1]) {
					t.Fatal("policy order changed", r.trace)
				}
			}
			before := append([]string(nil), r.trace...)
			copy := *milestone
			_, err = copy.Execute(context.Background(), r, ready, launch)
			requireExecutionCode(t, err, "execution_attempt_unknown", true)
			if !reflect.DeepEqual(before, r.trace) {
				t.Fatal("copy repeated native work")
			}
		})
	}
}

func TestHelperMilestoneKnownLaunchFailureDoesNotCompleteOrReplay(t *testing.T) {
	r, native := milestoneFixture("apply", true)
	r.Relaunch = true
	native.request = captureRequest(r)
	milestone, err := testMilestone(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	ready, err := milestone.Inspect(context.Background(), native)
	if err != nil {
		t.Fatal(err)
	}
	launch := newMilestoneLaunch(r, native)
	launch.err = &release.HelperRecoveryFailure{Code: "launch_failed", Phase: "refused", Cause: errors.New("original returned nonzero status")}
	result, err := milestone.Execute(context.Background(), native, ready, launch)
	if err != nil || result == nil || result.Phase != "launch_requested" || result.Code != "launch_failed" {
		t.Fatal(result, err)
	}
	if native.phase != "launch_requested" {
		t.Fatal("failed launch completed", native.trace)
	}
	for _, event := range native.trace {
		if event == "write:completed" {
			t.Fatal("failed launch completed")
		}
	}
	_, err = milestone.Execute(context.Background(), native, ready, launch)
	requireExecutionCode(t, err, "execution_attempt_unknown", true)
}

func TestHelperMilestoneCompensatesAndRelaunchesPrevious(t *testing.T) {
	for _, opaque := range []bool{false, true} {
		t.Run(fmt.Sprint(opaque), func(t *testing.T) {
			request, r := milestoneFixture("apply", false)
			request.Relaunch = true
			r.request = request
			m, _ := testMilestone(context.Background(), request)
			ready, err := m.Inspect(context.Background(), r)
			if err != nil {
				t.Fatal(err)
			}
			r.before = func(name string) error {
				if name == "matches" {
					if opaque {
						return errors.New("verification read failed")
					}
					r.match = false
				}
				return nil
			}
			result, err := m.Execute(context.Background(), r, ready, newMilestoneLaunch(request, r))
			code := "target_verification"
			if opaque {
				code = "apply_failed"
			}
			if err != nil || result == nil || *result != (Result{Phase: "rollback_completed", Code: code}) || !r.reject {
				t.Fatal("failed update did not restore and relaunch source", result, err, r.trace)
			}
			indexTrace(t, r.trace, "launch-previous")
			for _, s := range r.trace {
				if s == "launch" || s == "capture" {
					t.Fatal("failed target launched")
				}
			}
		})
	}
}

func TestHelperMilestoneRecoverRollbackAndHistoricalLaunch(t *testing.T) {
	for _, state := range []string{"prepared", "verified", "launch_requested", "completed", "rollback"} {
		t.Run(state, func(t *testing.T) {
			action := "recover"
			if state == "rollback" {
				action = "rollback"
			}
			request, r := milestoneFixture(action, false)
			request.Relaunch = true
			if state != "rollback" {
				r.phase = state
				if state != "prepared" {
					r.trees[client.EntryPrevious] = r.trees[client.EntryApp]
					r.trees[client.EntryApp] = r.trees[client.EntryStaged]
					delete(r.trees, client.EntryStaged)
				}
			}
			r.request = captureRequest(request)
			m, _ := testMilestone(context.Background(), request)
			ready, err := m.Inspect(context.Background(), r)
			if err != nil {
				t.Fatal(err)
			}
			result, err := m.Execute(context.Background(), r, ready, newMilestoneLaunch(request, r))
			want := map[string]string{"prepared": "cancelled", "verified": "completed", "launch_requested": "launch_requested", "completed": "completed", "rollback": "rollback_completed"}[state]
			if err != nil || result == nil || result.Phase != want {
				t.Fatal(result, err)
			}
			launches := 0
			for _, s := range r.trace {
				if s == "launch" {
					launches++
				}
			}
			if (state == "verified" && launches != 1) || (state != "verified" && launches != 0) {
				t.Fatal("terminal or historical launch replayed", r.trace)
			}
		})
	}
}

func TestHelperMilestoneFailedOrLateLaunchNeverCompletesOrRetries(t *testing.T) {
	for _, kind := range []string{"opaque", "cancel", "identity"} {
		t.Run(kind, func(t *testing.T) {
			request, r := milestoneFixture("apply", true)
			request.Relaunch = true
			location := "shared"
			request.InstallLocation = &location
			r.request = captureRequest(request)
			m, _ := testMilestone(context.Background(), request)
			ready, err := m.Inspect(context.Background(), r)
			if err != nil {
				t.Fatal(err)
			}
			launch := newMilestoneLaunch(request, r)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			cause := errors.New("private launcher failure")
			switch kind {
			case "opaque":
				launch.err = cause
			case "cancel":
				r.after = func(s string) {
					if s == "launch" {
						cancel()
					}
				}
			case "identity":
				launch.self = release.HelperSelfIdentity{}
			}
			result, err := m.Execute(ctx, r, ready, launch)
			var failure *Failure
			if result != nil || !errors.As(err, &failure) || !failure.Uncertain || r.phase == "completed" {
				t.Fatal("unknown launch became completed", result, err)
			}
			if kind == "opaque" && !errors.Is(err, cause) {
				t.Fatal("private cause lost")
			}
			if r.phase != "launch_requested" {
				t.Fatal("launch intent lost", r.phase)
			}
			before := append([]string(nil), r.trace...)
			_, err = m.Execute(context.Background(), r, ready, launch)
			requireExecutionCode(t, err, "execution_attempt_unknown", true)
			if !reflect.DeepEqual(before, r.trace) {
				t.Fatal("unknown launch retried")
			}
		})
	}
}

// These cases stop only the symbolic app policy at its journal seams. They
// record the phase a helper could leave behind at each write boundary; they do
// not qualify journal durability or any native recovery behavior.
func TestHelperMilestoneInterruptedApplyJournalWrites(t *testing.T) {
	for _, tc := range []struct {
		phase string
		when  string // before: write refusal; after: helper stops just after persistence
		want  string
	}{
		{"prepared", "before", ""}, {"prepared", "after", "prepared"},
		{"new_installed", "before", "prepared"}, {"new_installed", "after", "new_installed"},
		{"verified", "before", "new_installed"}, {"verified", "after", "verified"},
		{"launch_requested", "before", "verified"}, {"launch_requested", "after", "launch_requested"},
		{"completed", "before", "launch_requested"}, {"completed", "after", "completed"},
	} {
		t.Run(tc.phase+"/"+tc.when, func(t *testing.T) {
			request, r := milestoneFixture("apply", true)
			request.Relaunch = true
			r.request = captureRequest(request)
			m, err := testMilestone(context.Background(), request)
			if err != nil {
				t.Fatal(err)
			}
			ready, err := m.Inspect(context.Background(), r)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			writeEvent := "write:" + tc.phase
			if tc.phase == "prepared" {
				writeEvent = "prepare"
			}
			if tc.when == "before" {
				r.before = func(name string) error {
					if name == writeEvent {
						cancel() // model helper loss at the failed write; suppress compensation
						return errors.New("injected journal write refusal")
					}
					return nil
				}
			} else {
				r.after = func(name string) {
					if name == writeEvent {
						cancel()
					}
				}
			}
			launch := newMilestoneLaunch(request, r)
			_, _ = m.Execute(ctx, r, ready, launch)
			if r.phase != tc.want {
				t.Fatalf("persisted phase %q, want %q; trace=%v", r.phase, tc.want, r.trace)
			}
			app, hasApp := r.trees[client.EntryApp]
			prev, hasPrevious := r.trees[client.EntryPrevious]
			if tc.phase == "prepared" {
				staged, hasStaged := r.trees[client.EntryStaged]
				if !hasApp || app.build != request.Source || !hasStaged || staged.build != request.Target || hasPrevious {
					t.Fatalf("interrupted preparation pair changed: trees=%+v", r.trees)
				}
			} else if !hasApp || app.build != request.Target || !hasPrevious || prev.build != request.Source {
				t.Fatalf("interrupted target install pair changed: app=%+v previous=%+v trees=%+v", app, prev, r.trees)
			}
			launches := 0
			for _, event := range r.trace {
				if event == "launch" {
					launches++
				}
			}
			wantLaunches := 0
			if tc.phase == "completed" || tc.want == "completed" {
				wantLaunches = 1 // completion can fail only after LaunchTarget returned
			}
			if launches != wantLaunches {
				t.Fatalf("unexpected target launch count %d: %v", launches, r.trace)
			}
			before := append([]string(nil), r.trace...)
			_, retryErr := m.Execute(context.Background(), r, ready, launch)
			requireExecutionCode(t, retryErr, "execution_attempt_unknown", true)
			if !reflect.DeepEqual(before, r.trace) {
				t.Fatal("reusing attempt repeated launch or writes", r.trace)
			}
		})
	}
}

func TestHelperMilestoneInterruptedRollbackJournalWrites(t *testing.T) {
	for _, tc := range []struct {
		phase, when, want string
		launch            bool
	}{
		{"rollback_started", "before", "verified", false},
		{"rollback_started", "after", "rollback_started", false},
		{"rolled_back", "before", "rollback_started", false},
		{"rolled_back", "after", "rolled_back", false},
		{"rollback_launch_requested", "before", "rolled_back", true},
		{"rollback_launch_requested", "after", "rollback_launch_requested", true},
		{"rollback_completed", "before", "rollback_launch_requested", true},
		{"rollback_completed", "after", "rollback_completed", true},
	} {
		t.Run(tc.phase+"/"+tc.when, func(t *testing.T) {
			request, r := milestoneFixture("rollback", false)
			request.Relaunch = tc.launch
			r.request = captureRequest(request)
			m, err := testMilestone(context.Background(), request)
			if err != nil {
				t.Fatal(err)
			}
			ready, err := m.Inspect(context.Background(), r)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tc.when == "before" {
				r.before = func(name string) error {
					if name == "write:"+tc.phase {
						cancel()
						return errors.New("injected journal write refusal")
					}
					return nil
				}
			} else {
				r.after = func(name string) {
					if name == "write:"+tc.phase {
						cancel()
					}
				}
			}
			launch := newMilestoneLaunch(request, r)
			_, _ = m.Execute(ctx, r, ready, launch)
			if r.phase != tc.want {
				t.Fatalf("persisted phase %q, want %q; trace=%v", r.phase, tc.want, r.trace)
			}
			app, hasApp := r.trees[client.EntryApp]
			previous, hasPrevious := r.trees[client.EntryPrevious]
			failed, hasFailed := r.trees[client.EntryFailed]
			if (tc.want == "verified" || tc.want == "rollback_started") && tc.phase != "rolled_back" {
				if !hasApp || app.build != request.Target || !hasPrevious || previous.build != request.Source || hasFailed {
					t.Fatalf("rollback had not yet restored source: trees=%+v", r.trees)
				}
			} else if !hasApp || app.build != request.Source || hasPrevious || !hasFailed || failed.build != request.Target {
				t.Fatalf("rollback did not retain restored source and rejected target: trees=%+v", r.trees)
			}
			previousLaunches := 0
			for _, event := range r.trace {
				if event == "launch-previous" {
					previousLaunches++
				}
			}
			wantPreviousLaunches := 0
			if tc.phase == "rollback_completed" {
				wantPreviousLaunches = 1 // that write follows the completed launch call
			}
			if previousLaunches != wantPreviousLaunches {
				t.Fatalf("unexpected previous launch count %d: %v", previousLaunches, r.trace)
			}
			before := append([]string(nil), r.trace...)
			_, retryErr := m.Execute(context.Background(), r, ready, launch)
			requireExecutionCode(t, retryErr, "execution_attempt_unknown", true)
			if !reflect.DeepEqual(before, r.trace) {
				t.Fatal("reusing attempt relaunched or repeated writes", r.trace)
			}
		})
	}
}

func TestHelperMilestoneOneAttemptAndRequestCapture(t *testing.T) {
	request, r := milestoneFixture("apply", true)
	m, _ := testMilestone(context.Background(), request)
	*request.InstallLocation = "changed"
	request.Predecessor.Kind = "changed"
	request.LeaseIdentity.Inode = "changed"
	ready, err := m.Inspect(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	if ready.request.Predecessor.Kind == "changed" || ready.request.LeaseIdentity.Inode == "changed" || *ready.request.InstallLocation == "changed" {
		t.Fatal("request aliases escaped capture")
	}
	var wg sync.WaitGroup
	results := make(chan error, 8)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			copy := *m
			_, err := copy.Execute(context.Background(), r, ready, nil)
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	succeeded := 0
	for err := range results {
		if err == nil {
			succeeded++
		} else {
			requireExecutionCode(t, err, "execution_attempt_unknown", true)
		}
	}
	if succeeded != 1 {
		t.Fatal("concurrent copies split attempt", succeeded)
	}
}

func TestHelperMilestoneCancellationAndMissingReadinessConsume(t *testing.T) {
	for _, kind := range []string{"cancel", "missing", "mismatched"} {
		t.Run(kind, func(t *testing.T) {
			request, r := milestoneFixture("apply", true)
			m, _ := testMilestone(context.Background(), request)
			ready, err := m.Inspect(context.Background(), r)
			if err != nil {
				t.Fatal(err)
			}
			r.trace = nil
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch kind {
			case "cancel":
				cancel()
			case "missing":
				ready = nil
			case "mismatched":
				ready.request.Target.BuildID = "changed"
			}
			_, err = m.Execute(ctx, r, ready, nil)
			if err == nil || len(r.trace) != 0 {
				t.Fatal("invalid invocation reached runtime", r.trace)
			}
			_, err = m.Execute(context.Background(), r, ready, nil)
			requireExecutionCode(t, err, "execution_attempt_unknown", true)
			if len(r.trace) != 0 {
				t.Fatal("invalid invocation was rearmed")
			}
		})
	}
}

// Boot-like adapter of the ORIGINAL recovery owner for pure composition tests.
type testRecoveryPolicies struct{}

func (testRecoveryPolicies) Observe(ctx context.Context, r release.HelperRequest, o client.HelperRecoveryObservation) (capability.HelperRecoveryInspection, error) {
	return recovery.Policies{}.Observe(ctx, r, o)
}
func (testRecoveryPolicies) Bind(ctx context.Context, r release.HelperRequest, n client.HelperRecoveryRuntime) (capability.HelperRecoveryReconciliation, error) {
	return recovery.Policies{}.Bind(ctx, r, n)
}
func testMilestone(ctx context.Context, r release.HelperRequest) (*Milestone, error) {
	return NewMilestone(ctx, r, testRecoveryPolicies{})
}

// Missing composition is a closed refusal, not a substitute policy or panic.
type missingRecoveryPolicies struct{}

func (missingRecoveryPolicies) Observe(context.Context, release.HelperRequest, client.HelperRecoveryObservation) (capability.HelperRecoveryInspection, error) {
	return nil, nil
}
func (missingRecoveryPolicies) Bind(context.Context, release.HelperRequest, client.HelperRecoveryRuntime) (capability.HelperRecoveryReconciliation, error) {
	return nil, nil
}
func TestHelperMilestoneMissingRecoveryPoliciesRefuse(t *testing.T) {
	for _, returnedNil := range []bool{false, true} {
		t.Run(fmt.Sprint(returnedNil), func(t *testing.T) {
			request, native := milestoneFixture("recover", false)
			native.phase = "prepared"
			var policies []capability.HelperRecoveryPolicies
			if returnedNil {
				policies = append(policies, missingRecoveryPolicies{})
			}
			milestone, err := NewMilestone(context.Background(), request, policies...)
			if err != nil {
				t.Fatal(err)
			}
			copy := *milestone
			result, err := milestone.Execute(context.Background(), native, nil, nil)
			requireExecutionCode(t, err, "recovery_policy_required", false)
			if result != nil {
				t.Fatal("missing policy returned a result")
			}
			requireNoEffect(t, native)
			_, err = copy.Execute(context.Background(), native, nil, nil)
			requireExecutionCode(t, err, "execution_attempt_unknown", true)
			request.Relaunch = true
			ready, err := InspectInstallation(context.Background(), request, native, policies...)
			requireExecutionCode(t, err, "recovery_policy_required", false)
			if ready != nil {
				t.Fatal("missing inspection policy returned readiness")
			}
			requireNoEffect(t, native)
		})
	}
}

// Symbolic late-boundary substitution, after the pre-ACK readiness and its
// admitted recheck. Native CAS and namespace custody remain separate gates.
func TestHelperMilestoneClosedRollbackKeepsOriginalBinding(t *testing.T) {
	for _, fault := range []string{"app", "previous", "revision", "phase"} {
		t.Run(fault, func(t *testing.T) {
			request, r := milestoneFixture("rollback", true)
			milestone, err := testMilestone(context.Background(), request)
			if err != nil {
				t.Fatal(err)
			}
			ready, err := milestone.Inspect(context.Background(), r)
			if err != nil {
				t.Fatal(err)
			}
			changed := false
			r.after = func(point string) {
				if point != "fence" || changed {
					return
				}
				changed = true
				switch fault {
				case "app", "previous":
					entry := client.EntryApp
					if fault == "previous" {
						entry = client.EntryPrevious
					}
					tree := r.trees[entry]
					tree.identity.Inode = "999"
					r.trees[entry] = tree
				case "revision":
					r.revision++
				case "phase":
					r.phase = "launch_requested"
					r.revision++
				}
			}
			result, err := milestone.Execute(context.Background(), r, ready, nil)
			if !changed || result != nil || err == nil {
				t.Fatalf("late %s substitution accepted: result=%v error=%v", fault, result, err)
			}
			requireNoEffect(t, r)
		})
	}
}

func TestHelperMilestoneClosedRollbackNeverAdoptsLatePair(t *testing.T) {
	for _, entry := range []client.HelperRecoveryEntry{client.EntryApp, client.EntryPrevious} {
		t.Run(fmt.Sprint(entry), func(t *testing.T) {
			request, r := milestoneFixture("rollback", true)
			milestone, err := testMilestone(context.Background(), request)
			if err != nil {
				t.Fatal(err)
			}
			ready, err := milestone.Inspect(context.Background(), r)
			if err != nil {
				t.Fatal(err)
			}
			replaced := false
			r.before = func(point string) error {
				if point == "write:rollback_started" && !replaced {
					replaced = true
					tree := r.trees[entry]
					tree.identity.Inode = "999"
					r.trees[entry] = tree
				}
				return nil
			}
			result, err := milestone.Execute(context.Background(), r, ready, nil)
			if result != nil || !replaced {
				t.Fatal("late substitution was not exercised", result, err)
			}
			requireExecutionCode(t, err, "exchange_identity", true)
			if r.trees[entry].identity.Inode != "999" || r.phase != "rollback_started" {
				t.Fatal("replacement displaced or falsely completed", r.trace)
			}
			for _, point := range r.trace {
				if strings.HasPrefix(point, "rename:") || point == "write:rolled_back" {
					t.Fatal("execution continued after changed identity", r.trace)
				}
			}
		})
	}
}

func TestMilestonesKeepTheMilestoneValuesAndErrors(t *testing.T) {
	ctx := context.Background()
	r := release.HelperRequest{Action: "apply"}
	m, err := Milestones{}.New(ctx, r)
	if err != nil || m == nil {
		t.Fatal(m, err)
	}
	if _, err = (Milestones{}).New(ctx, release.HelperRequest{Action: "relaunch"}); err == nil {
		t.Fatal("unsupported action accepted")
	} else if f, ok := err.(*Failure); !ok || f.Code != "input" {
		t.Fatalf("error not passed unchanged: %#v", err)
	}
	if none, err := (Milestones{}).New(ctx, release.HelperRequest{Action: "nope"}); none != nil || err == nil {
		t.Fatal("a refused construction returned a Milestone")
	}
	if _, err = (Milestones{}).New(ctx, r, nil, nil); err == nil {
		t.Fatal("two recovery policies accepted")
	}
	// A canceled Inspect returns the Milestone's own failure and no readiness:
	// a nil readiness is never a non-nil interface.
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	ready, err := m.Inspect(canceled, nil)
	if ready != nil || err == nil {
		t.Fatalf("canceled inspect: %v %v", ready, err)
	}
	// Execute consumes the one attempt even with no runtime, and reports the
	// Milestone's internal refusal unchanged with no result.
	result, err := m.Execute(ctx, nil, ready)
	if result != nil {
		t.Fatal("result without runtime")
	}
	if f, ok := err.(*Failure); !ok || f.Code != "internal" || !f.Internal {
		t.Fatalf("execute error %#v", err)
	}
	if _, err = m.Execute(ctx, nil, nil); err == nil {
		t.Fatal("second execute accepted")
	} else if f, ok := err.(*Failure); !ok || f.Code != "execution_attempt_unknown" || !f.Uncertain {
		t.Fatalf("second execute error %#v", err)
	}
}
