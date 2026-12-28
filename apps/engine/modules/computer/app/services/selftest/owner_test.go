package selftest

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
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
	process                       ShellProcess
	check                         *client.SelfTestCheck
	checkErr                      error
	calls                         []string
	requests                      []client.SelfTestCheckInput
}

var unavailable = &mutation.SelfTestFailure{Workspace: &mutation.SelfTestCode{Code: "COMPUTER_AUTHORITY_STORE_UNAVAILABLE", Retry: "never"}}

func (s *stepsDouble) Selected() bool { return !s.unselected }
func (s *stepsDouble) Routed() bool   { return !s.unrouted }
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
func (s *stepsDouble) Shell(ShellKind, string, string, string, string) (ShellProcess, error) {
	s.calls = append(s.calls, "shell")
	return s.process, s.shellErr
}
func (s *stepsDouble) Bound(client.SelfTestCheckKind) bool { return !s.unbound }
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

func TestReadFailedFailsOnlyKnownRefusals(t *testing.T) {
	for _, code := range []string{"AUTHORITY_CAPABILITY_DENIED", "AUTHORITY_PATH_DENIED", "WORKSPACE_PATH_REFUSED", "WORKSPACE_NOT_FOUND", "WORKSPACE_NOT_A_FILE", "WORKSPACE_FILE_TOO_LARGE", "WORKSPACE_NOT_TEXT"} {
		if out := readFailed("read", "op", &mutation.SelfTestFailure{Workspace: &mutation.SelfTestCode{Code: code, Retry: "never"}}); out.Status != "fail" || out.Code != code {
			t.Fatal(code, out)
		}
		if out := readFailed("read", "op", &mutation.SelfTestFailure{Workspace: &mutation.SelfTestCode{Code: code, Retry: "later"}}); out.Status != "unknown" || out.Code != "" {
			t.Fatal(code, out)
		}
	}
	for _, err := range []error{unavailable, errors.New("lost"), &mutation.SelfTestFailure{Mutation: &mutation.SelfTestCode{Code: "WORKSPACE_NOT_FOUND", Retry: "never"}}} {
		if out := readFailed("read", "op", err); out.Status != "unknown" || out.Code != "" {
			t.Fatal(err, out)
		}
	}
}

func planIDs(t *testing.T, version uint8) IDs {
	t.Helper()
	ids, ok := DeriveIDs(original, version, func(id string) bool { return id != "" })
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
		ids       IDs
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
	defer func() { _, _ = h.v.AbandonRun(context.Background(), AbandonRunCommand{Run: held}) }()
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
	completed := &selftest.Outcome{OperationID: ids.Edit, Phase: "completed", Publication: "durable", Receipt: true, AfterSHA256: FileHash(FileAfter)}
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
		{OperationID: "other", Phase: "completed", Publication: "durable", Receipt: true, AfterSHA256: FileHash(FileAfter)},
		{OperationID: ids.Edit, Phase: "completed", Publication: "durable", AfterSHA256: FileHash(FileAfter)},
		{OperationID: ids.Edit, Phase: "completed", Publication: "durable", Receipt: true, AfterSHA256: FileHash(FileBefore)},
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

func TestWorkspaceChecksDecideFromTheirFacts(t *testing.T) {
	h := newHarness(t, context.Background())
	ids := planIDs(t, 3)
	leaf := mutation.ScratchPath(original)
	for _, c := range []struct {
		name         string
		check        *client.SelfTestCheck
		err          error
		status, code string
		kind         client.SelfTestCheckKind
		path         string
	}{
		{"catalogue", &client.SelfTestCheck{Match: true, MatchCode: mismatch}, nil, "pass", "", client.SelfTestCatalogue, ""},
		{"catalogue", &client.SelfTestCheck{MatchCode: "WORKSPACE_PATH_REFUSED"}, nil, "fail", "WORKSPACE_PATH_REFUSED", client.SelfTestCatalogue, ""},
		{"catalogue", nil, nil, "fail", mismatch, client.SelfTestCatalogue, ""},
		{"bootstrap", &client.SelfTestCheck{Complete: true, WorkspaceID: "work", RelativeDirectory: "."}, nil, "pass", "", client.SelfTestBootstrap, "."},
		{"bootstrap", &client.SelfTestCheck{Complete: true, WorkspaceID: "other", RelativeDirectory: "."}, nil, "fail", mismatch, client.SelfTestBootstrap, "."},
		{"list", &client.SelfTestCheck{Entries: []string{"check.txt"}}, nil, "pass", "", client.SelfTestList, leaf},
		{"list", &client.SelfTestCheck{Entries: []string{"check.txt"}, Truncated: true}, nil, "unknown", "SELF_TEST_SCAN_LIMITED", client.SelfTestList, leaf},
		{"list", nil, &mutation.SelfTestFailure{Workspace: &mutation.SelfTestCode{Code: "AUTHORITY_CAPABILITY_DENIED", Retry: "never"}}, "fail", "AUTHORITY_CAPABILITY_DENIED", client.SelfTestList, leaf},
		{"search", &client.SelfTestCheck{Matches: []client.SelfTestMatch{{Path: leaf + "/check.txt", Line: 1, Text: "Farol self-test verified"}}}, nil, "pass", "", client.SelfTestSearch, leaf + "/check.txt"},
		{"directory search", &client.SelfTestCheck{Matches: []client.SelfTestMatch{{Path: leaf + "/check.txt", Line: 1, Text: "Farol self-test verified"}}}, nil, "pass", "", client.SelfTestSearch, leaf},
		{"search", &client.SelfTestCheck{ScanLimited: true}, nil, "unknown", "SELF_TEST_SCAN_LIMITED", client.SelfTestSearch, leaf + "/check.txt"},
		{"search", &client.SelfTestCheck{Matches: []client.SelfTestMatch{{Path: leaf + "/check.txt", Line: 2, Text: "Farol self-test verified"}}}, nil, "fail", mismatch, client.SelfTestSearch, leaf + "/check.txt"},
		{"read", &client.SelfTestCheck{Text: FileAfter, Bytes: uint64(len(FileAfter)), SHA256: FileHash(FileAfter)}, nil, "pass", "", client.SelfTestRead, leaf + "/check.txt"},
		{"read", &client.SelfTestCheck{Text: FileAfter, Bytes: uint64(len(FileAfter)), SHA256: FileHash(FileAfter), Paged: true}, nil, "fail", mismatch, client.SelfTestRead, leaf + "/check.txt"},
		{"read", nil, errors.New("lost"), "unknown", "", client.SelfTestRead, leaf + "/check.txt"},
	} {
		run := readyRun(t, h)
		steps := &stepsDouble{check: c.check, checkErr: c.err}
		owner := PlanOwnerFixture{IDs: ids, Workspace: "work", Steps: steps, Run: run}.Owner(h.v)
		out := owner.WorkspaceCheck(context.Background(), c.name, "call")
		if out.Status != c.status || out.Code != c.code || out.Name != c.name || out.Operation != "call" {
			t.Fatal(c.name, c.check, out)
		}
		if len(steps.requests) != 1 || steps.requests[0].Kind != c.kind || steps.requests[0].RelativePath != c.path || steps.requests[0].WorkspaceID != "work" || steps.calls[0] != "confirm" {
			t.Fatal(c.name, steps.calls, steps.requests)
		}
		if RunFixtureOf(run).Active {
			t.Fatal("check kept its call")
		}
		releaseRun(h, run)
	}
}

func TestWorkspaceChecksRefuseBeforeTheirCall(t *testing.T) {
	h := newHarness(t, context.Background())
	ids := planIDs(t, 2)
	run := readyRun(t, h)
	for _, c := range []struct {
		name  string
		steps *stepsDouble
		call  string
	}{
		{"list", &stepsDouble{unrouted: true}, "call"},
		{"list", &stepsDouble{}, ""},
		{"unknown name", &stepsDouble{}, "call"},
		{"read", &stepsDouble{unbound: true}, "call"},
		{"list", &stepsDouble{confirmErr: &mutation.SelfTestFailure{Workspace: &mutation.SelfTestCode{Code: "AUTHORITY_PATH_DENIED", Retry: "never"}}}, "call"},
	} {
		owner := PlanOwnerFixture{IDs: ids, Workspace: "work", Steps: c.steps, Run: run}.Owner(h.v)
		out := owner.WorkspaceCheck(context.Background(), c.name, c.call)
		if out.Status == "pass" || len(c.steps.requests) != 0 {
			t.Fatal(c.name, out, c.steps.calls)
		}
		if c.steps.confirmErr != nil && (out.Status != "fail" || out.Code != "AUTHORITY_PATH_DENIED") {
			t.Fatal("confirm refusal", out)
		}
	}
	// Another plan's run never borrows this one's custody.
	steps := &stepsDouble{}
	foreign := planIDs(t, 2)
	foreign.Run = other
	owner := PlanOwnerFixture{IDs: foreign, Workspace: "work", Steps: steps, Run: run}.Owner(h.v)
	if out := owner.WorkspaceCheck(context.Background(), "list", "call"); out.Status != "unknown" || len(steps.calls) != 0 {
		t.Fatal("foreign run", out)
	}
}

// readyRun is a run of h whose fixture edit is durable and whose custody it
// keeps, ready for its workspace checks.
func readyRun(t *testing.T, h *harness) *Run {
	t.Helper()
	run := h.created(t, custodyDouble{name: "dir", log: new([]string)})
	EditRun(run, func(f *RunFixture) {
		f.FixtureFileIdentity, f.FixtureCustody = mutation.DirectoryIdentity{Device: "1", Inode: "3"}, custodyDouble{name: "file", log: new([]string)}
		f.FixtureFileHash, f.FixtureEditStarted, f.FixtureOperation = FileHash(FileAfter), true, "edit"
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
