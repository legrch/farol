package selftest

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	testplan "github.com/legrch/farol/apps/engine/modules/computer/domain/plan"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/selftest"
)

// stepsDouble records each effect a plan owner calls and answers with its
// fields.
type stepsDouble struct {
	unselected, unrouted, unbound bool
	confirmErr                    error
	createOut, mutateOut, observe *selftest.Outcome
	cleanupOut                    *selftest.Outcome
	createErr, mutateErr          error
	observeErr, cleanupErr        error
	shellErr                      error
	process                       shellProcess
	check                         *client.SelfTestCheck
	checkErr                      error
	calls                         []string
	requests                      []client.SelfTestCheckInput
}

var unavailable = &mutation.SelfTestFailure{Workspace: &mutation.SelfTestCode{Code: "COMPUTER_AUTHORITY_STORE_UNAVAILABLE", Retry: "never"}}

func (s *stepsDouble) Selected() bool { return !s.unselected }

func (s *stepsDouble) Routed() bool { return !s.unrouted }

func (s *stepsDouble) Confirm(context.Context) error {
	s.calls = append(s.calls, "confirm")
	return s.confirmErr
}

func (s *stepsDouble) Unavailable() error { return unavailable }

func (s *stepsDouble) CreateScratch(context.Context, *Run, string, string) (*selftest.Outcome, error) {
	s.calls = append(s.calls, "create")
	return s.createOut, s.createErr
}

func (s *stepsDouble) Mutate(_ context.Context, _ *Run, operation, _ string, _ bool) (*selftest.Outcome, error) {
	s.calls = append(s.calls, "mutate "+operation)
	return s.mutateOut, s.mutateErr
}

func (s *stepsDouble) Observe(context.Context, string, string, string) (*selftest.Outcome, error) {
	s.calls = append(s.calls, "observe")
	return s.observe, s.observeErr
}

func (s *stepsDouble) Cleanup(context.Context, *Run) (*selftest.Outcome, error) {
	s.calls = append(s.calls, "cleanup")
	return s.cleanupOut, s.cleanupErr
}

func (s *stepsDouble) Shell(ShellKind, string, string, string, string) (shellProcess, error) {
	s.calls = append(s.calls, "shell")
	return s.process, s.shellErr
}

func (s *stepsDouble) Bound(selftest.CheckKind) bool { return !s.unbound }

func (s *stepsDouble) Check(_ context.Context, r client.SelfTestCheckInput) (*client.SelfTestCheck, error) {
	s.calls = append(s.calls, "check "+string(r.Kind))
	s.requests = append(s.requests, r)
	return s.check, s.checkErr
}

func TestFailedClassifiesEachEffectError(t *testing.T) {
	for _, c := range []struct {
		name         string
		err          error
		status, code string
	}{
		{"unclassified", errors.New("lost"), "unknown", ""},
		{"unsettled", &mutation.SelfTestFailure{Unsettled: true, Mutation: &mutation.SelfTestCode{Code: "AUTHORITY_PATH_DENIED", Retry: "never"}}, "unknown", ""},
		{"refused mutation", &mutation.SelfTestFailure{Mutation: &mutation.SelfTestCode{Code: "AUTHORITY_PATH_DENIED", Retry: "never"}}, "fail", "AUTHORITY_PATH_DENIED"},
		{"unknown mutation", &mutation.SelfTestFailure{Mutation: &mutation.SelfTestCode{Code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN", Retry: "never"}}, "unknown", "WORKSPACE_MUTATION_OUTCOME_UNKNOWN"},
		{"retryable mutation", &mutation.SelfTestFailure{Mutation: &mutation.SelfTestCode{Code: "X", Retry: "later"}}, "unknown", "X"},
		{"mutation before workspace", &mutation.SelfTestFailure{Mutation: &mutation.SelfTestCode{Code: "M", Retry: "never"}, Workspace: &mutation.SelfTestCode{Code: "W", Retry: "never"}}, "fail", "M"},
		// A workspace failure also follows a possible effect without custody.
		{"workspace", unavailable, "unknown", "COMPUTER_AUTHORITY_STORE_UNAVAILABLE"},
		{"empty", &mutation.SelfTestFailure{}, "unknown", ""},
	} {
		out := failed("step", "op", c.err)
		if out.Status != c.status || out.Code != c.code || out.Name != "step" || out.Operation != "op" {
			t.Fatal(c.name, out)
		}
	}
}

func planIDs(t *testing.T, version uint8) testplan.IDs {
	t.Helper()
	ids, ok := testplan.DeriveIDs(original, version, func(id string) bool { return id != "" })
	if !ok {
		t.Fatal("ids")
	}
	return ids
}

func TestCreateOpensOneRunAndAbandonsItOnAnEffectError(t *testing.T) {
	h := newHarness(t, context.Background())
	steps := &stepsDouble{createErr: &mutation.SelfTestFailure{Mutation: &mutation.SelfTestCode{Code: "AUTHORITY_PATH_DENIED", Retry: "never"}}}
	owner := PlanOwnerFixture{IDs: planIDs(t, 4), Workspace: "work", Steps: steps}.Owner(h.v)
	out := owner.Create(context.Background())
	if out.Status != "fail" || out.Code != "AUTHORITY_PATH_DENIED" || out.Name != "scratch" || out.Operation != original {
		t.Fatal("create", out)
	}
	run := PlanOwnerRun(owner)
	if run == nil || h.v.s.run != nil {
		t.Fatal("the refused creation kept its run")
	}
	// A second plan's run is admitted only after the first was abandoned.
	if _, err := h.v.BeginRun(context.Background(), BeginRunCommand{OperationID: other, Workspace: "work"}); err != nil {
		t.Fatal("abandoned run still held", err)
	}
	if len(steps.calls) != 2 || steps.calls[0] != "confirm" || steps.calls[1] != "create" {
		t.Fatal(steps.calls)
	}
}

func TestCreateRefusesBeforeAnyEffect(t *testing.T) {
	h := newHarness(t, context.Background())
	ids := planIDs(t, 2)
	mixed := ids
	mixed.Write = "other-write"
	for _, c := range []struct {
		name      string
		ids       testplan.IDs
		workspace string
		steps     *stepsDouble
	}{
		{"unselected", ids, "work", &stepsDouble{unselected: true}},
		{"mixed ids", mixed, "work", &stepsDouble{}},
		{"workspace", ids, "", &stepsDouble{}},
	} {
		owner := PlanOwnerFixture{IDs: c.ids, Workspace: c.workspace, Steps: c.steps}.Owner(h.v)
		if out := owner.Create(context.Background()); out.Status != "unknown" || len(c.steps.calls) != 0 || PlanOwnerRun(owner) != nil {
			t.Fatal(c.name, out, c.steps.calls)
		}
	}
	confirm := &stepsDouble{confirmErr: unavailable}
	owner := PlanOwnerFixture{IDs: ids, Workspace: "work", Steps: confirm}.Owner(h.v)
	if out := owner.Create(context.Background()); out.Status != "unknown" || out.Code != "COMPUTER_AUTHORITY_STORE_UNAVAILABLE" || PlanOwnerRun(owner) != nil || len(confirm.calls) != 1 {
		t.Fatal("confirm", out)
	}
	// A run already held refuses the second as the store's refusal.
	held := h.begin(t)
	defer func() { _, _ = ForRun(h.v, held).AbandonRun(context.Background(), AbandonRunCommand{}) }()
	steps := &stepsDouble{}
	owner = PlanOwnerFixture{IDs: planIDs(t, 1), Workspace: "work", Steps: steps}.Owner(h.v)
	if out := owner.Create(context.Background()); out.Status != "unknown" || out.Code != "COMPUTER_AUTHORITY_STORE_UNAVAILABLE" || PlanOwnerRun(owner) != nil || len(steps.calls) != 1 {
		t.Fatal("second run", out, steps.calls)
	}
}

func TestDurableOutcomesDecideTheSteps(t *testing.T) {
	h := newHarness(t, context.Background())
	run := h.begin(t)
	ids := planIDs(t, 1)
	completed := &selftest.Outcome{OperationID: ids.Edit, Phase: "completed", Publication: "durable", Receipt: true, AfterSHA256: fileHash(fileAfter)}
	failedOut := &selftest.Outcome{Phase: "failed", Publication: "durable", FailureCode: "WORKSPACE_NOT_FOUND"}
	pending := &selftest.Outcome{Phase: "completed", Publication: "pending", Receipt: true}
	for _, c := range []struct {
		out          *selftest.Outcome
		status, code string
	}{{completed, "pass", ""}, {failedOut, "fail", "WORKSPACE_NOT_FOUND"}, {pending, "unknown", ""}, {nil, "unknown", ""}} {
		steps := &stepsDouble{mutateOut: c.out, observe: c.out, cleanupOut: c.out}
		owner := PlanOwnerFixture{IDs: ids, Workspace: "work", Steps: steps, Run: run}.Owner(h.v)
		for _, out := range []selftest.Step{owner.Write(context.Background()), owner.Edit(context.Background()), owner.Cleanup(context.Background())} {
			if out.Status != c.status || out.Code != c.code {
				t.Fatal(c.out, out)
			}
		}
		observed := owner.Observe(context.Background())
		if want := c.status == "pass"; (observed.Status == "pass") != want || observed.Code != "" {
			t.Fatal("observe", c.out, observed)
		}
	}
	// The observation passes only on the original edit's own receipt.
	for _, out := range []*selftest.Outcome{
		{OperationID: "other", Phase: "completed", Publication: "durable", Receipt: true, AfterSHA256: fileHash(fileAfter)},
		{OperationID: ids.Edit, Phase: "completed", Publication: "durable", AfterSHA256: fileHash(fileAfter)},
		{OperationID: ids.Edit, Phase: "completed", Publication: "durable", Receipt: true, AfterSHA256: fileHash(fileBefore)},
	} {
		owner := PlanOwnerFixture{IDs: ids, Workspace: "work", Steps: &stepsDouble{observe: out}, Run: run}.Owner(h.v)
		if step := owner.Observe(context.Background()); step.Status != "unknown" {
			t.Fatal("observe passed", out, step)
		}
	}
	// Without a run no step has an effect.
	steps := &stepsDouble{}
	owner := PlanOwnerFixture{IDs: ids, Workspace: "work", Steps: steps}.Owner(h.v)
	for _, out := range []selftest.Step{owner.Write(context.Background()), owner.Edit(context.Background()), owner.Observe(context.Background()), owner.Cleanup(context.Background()), owner.WorkspaceCheck(context.Background(), "list", "call")} {
		if out.Status != "unknown" {
			t.Fatal("no run", out)
		}
	}
	if len(steps.calls) != 0 {
		t.Fatal("effects without a run", steps.calls)
	}
}

func TestShellStepJoinsItsProcessCollection(t *testing.T) {
	h := newHarness(t, context.Background())
	ids := planIDs(t, 1)
	process := &processDouble{final: confirmed("farol self-test\n")}
	steps := &stepsDouble{process: process}
	owner := PlanOwnerFixture{IDs: ids, Workspace: "work", Steps: steps}.Owner(h.v)
	// No collector recorded for the process: the step is unknown.
	if out := owner.Shell(context.Background(), ShellQuick); out.Status != "unknown" || out.Handle != "handle" || out.Name != "shell" || out.Operation != ids.Quick {
		t.Fatal("uncollected shell", out)
	}
	steps = &stepsDouble{shellErr: errors.New("refused")}
	owner = PlanOwnerFixture{IDs: ids, Workspace: "work", Steps: steps}.Owner(h.v)
	if out := owner.Shell(context.Background(), ShellCancel); out.Status != "unknown" || out.Name != "shell cancel" || out.Operation != ids.Cancel || out.Handle != "" {
		t.Fatal("unavailable shell", out)
	}
	invalid := ids
	invalid.QuickCancel = invalid.Quick
	steps = &stepsDouble{process: &processDouble{}}
	owner = PlanOwnerFixture{IDs: invalid, Workspace: "work", Steps: steps}.Owner(h.v)
	if out := owner.Shell(context.Background(), ShellQuick); out.Status != "unknown" || len(steps.calls) != 0 {
		t.Fatal("invalid shell", out)
	}
}

// readyRun is a run of h whose fixture edit is durable and whose custody it
// keeps, ready for its workspace checks.
func readyRun(t *testing.T, h *harness) *Run {
	t.Helper()
	run := h.created(t, custodyDouble{name: "dir", log: new([]string)})
	EditRun(run, func(f *RunFixture) {
		f.FixtureFileIdentity, f.FixtureCustody = mutation.DirectoryIdentity{Device: "1", Inode: "3"}, custodyDouble{name: "file", log: new([]string)}
		f.FixtureFileHash, f.FixtureEditStarted, f.FixtureOperation = fileHash(fileAfter), true, "edit"
	})
	return run
}

// releaseRun drops run and its record, so the harness can begin another.
func releaseRun(h *harness, run *Run) {
	h.l.With(func(repo.LedgerHeld[*Attempt]) { h.v.s.run = nil })
	delete(h.l.records, run.operation)
}

func TestStepsNeverRepeatAnEffectAfterAnUnknownOutcome(t *testing.T) {
	h := newHarness(t, context.Background())
	run := h.begin(t)
	ids := planIDs(t, 1)
	lost := &mutation.SelfTestFailure{Unsettled: true}
	steps := &stepsDouble{mutateErr: lost, observeErr: lost, cleanupErr: lost}
	owner := PlanOwnerFixture{IDs: ids, Workspace: "work", Steps: steps, Run: run}.Owner(h.v)
	for _, out := range []selftest.Step{owner.Write(context.Background()), owner.Edit(context.Background()), owner.Observe(context.Background()), owner.Cleanup(context.Background())} {
		if out.Status != "unknown" || out.Code != "" {
			t.Fatal("unknown effect settled", out)
		}
	}
	want := []string{"mutate " + ids.Write, "mutate " + ids.Edit, "observe", "cleanup"}
	if len(steps.calls) != len(want) {
		t.Fatal("an effect was repeated", steps.calls)
	}
	for i := range want {
		if steps.calls[i] != want[i] {
			t.Fatal("an effect was repeated", steps.calls)
		}
	}
	// A shell check whose process outcome is lost is unknown after one start.
	process := &processDouble{startErr: errors.New("lost")}
	owner = PlanOwnerFixture{IDs: ids, Workspace: "work", Steps: &stepsDouble{process: process}}.Owner(h.v)
	if out := owner.Shell(context.Background(), ShellQuick); out.Status != "unknown" || out.Code != "PROCESS_OUTCOME_UNKNOWN" || process.starts != 1 {
		t.Fatal("shell start repeated", out, process.starts)
	}
}
