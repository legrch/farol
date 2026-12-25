package selftest

import (
	"context"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// plannedOwner records each step it is asked for and reports status for
// failAt, pass for every other step. cleanupStatus, when set, is cleanup's.
type plannedOwner struct {
	calls                         []string
	failAt, status, cleanupStatus string
	ids                           IDs
}

func (p *plannedOwner) step(name string) Step {
	p.calls = append(p.calls, name)
	status := "pass"
	if name == p.failAt {
		status = p.status
	}
	return Step{Name: name, Status: status, Operation: p.operation(name)}
}

// operation is a step's original operation: its own ID when the owner has
// IDs, else a name of its own.
func (p *plannedOwner) operation(name string) string {
	if p.ids.Run == "" {
		return name + "-original"
	}
	return map[string]string{"scratch": p.ids.Run, "write": p.ids.Write, "edit": p.ids.Edit, "mutation read": p.ids.Edit, "cleanup": p.ids.Run,
		"shell": p.ids.Quick, "shell cancel": p.ids.Cancel, "git availability": p.ids.GitVersion}[name]
}
func (p *plannedOwner) Create(context.Context) Step  { return p.step("scratch") }
func (p *plannedOwner) Write(context.Context) Step   { return p.step("write") }
func (p *plannedOwner) Edit(context.Context) Step    { return p.step("edit") }
func (p *plannedOwner) Observe(context.Context) Step { return p.step("mutation read") }
func (p *plannedOwner) Cleanup(context.Context) Step {
	out := p.step("cleanup")
	if p.cleanupStatus != "" {
		out.Status = p.cleanupStatus
	}
	return out
}
func (p *plannedOwner) Shell(_ context.Context, kind ShellKind) Step {
	if kind == ShellQuick {
		return p.step("shell")
	}
	if kind == ShellGitVersion {
		return p.step("git availability")
	}
	return p.step("shell cancel")
}
func (p *plannedOwner) WorkspaceCheck(_ context.Context, name, operation string) Step {
	out := p.step(name)
	out.Operation = operation
	return out
}
func (p *plannedOwner) IDs() IDs { return p.ids }

// blockingOwner blocks its first step until release.
type blockingOwner struct {
	*plannedOwner
	entered, release chan struct{}
}

func (p *blockingOwner) Create(ctx context.Context) Step {
	close(p.entered)
	<-p.release
	return p.plannedOwner.Create(ctx)
}

func validID(id string) bool { return id != "" }

func mustIDs(t *testing.T, version uint8) IDs {
	t.Helper()
	ids, ok := DeriveIDs(original, version, validID)
	if !ok {
		t.Fatal("invalid IDs", version)
	}
	return ids
}

func TestPlanV4RunsGitAvailabilityOnceAndDoesNotClaimHooks(t *testing.T) {
	ids := mustIDs(t, 4)
	for _, status := range []string{"pass", "fail", "unknown"} {
		p := &plannedOwner{failAt: "git availability", status: status, ids: ids}
		out := runReadPlan(context.Background(), p, true, true)
		if len(p.calls) != 14 || p.calls[10] != "cleanup" || p.calls[13] != "git availability" || out.Steps[13].Status != status {
			t.Fatal("Git check order or outcome incorrect", status, out, p.calls)
		}
		if status == "pass" && (out.Status != "partial" || len(out.Steps) != 15 || out.Steps[14].Status != "not_tested") {
			t.Fatal("Git availability promoted to hooks proof", out)
		}
		if status != "pass" && (out.Status != map[string]string{"fail": "fail", "unknown": "unknown"}[status] || len(out.Steps) != 14) {
			t.Fatal("Git failure or unknown was hidden", out)
		}
	}
}

func TestPlanRunsCleanupBeforeShellAndStopsUnknown(t *testing.T) {
	for _, name := range []string{"", "scratch", "write", "edit", "mutation read", "cleanup", "shell", "shell cancel"} {
		p := &plannedOwner{failAt: name, status: "unknown"}
		out := runPlan(context.Background(), p)
		if name == "" {
			if out.Status != "partial" || len(out.Steps) != 9 || len(p.calls) != 7 || p.calls[4] != "cleanup" || p.calls[5] != "shell" {
				t.Fatal("wrong success order", out, p.calls)
			}
			continue
		}
		if out.Status != "unknown" || len(p.calls) == 0 || p.calls[len(p.calls)-1] != name || out.Steps[len(out.Steps)-1].Operation != name+"-original" {
			t.Fatal("unknown lost or repeated", name, out, p.calls)
		}
	}
	p := &plannedOwner{failAt: "write", status: "fail"}
	if out := runPlan(context.Background(), p); out.Status != "fail" || len(p.calls) != 2 {
		t.Fatal("refusal continued", out)
	}
}

func TestPlanV2CleansOnceAfterKnownReadFailure(t *testing.T) {
	ids := mustIDs(t, 2)
	for _, name := range []string{"catalogue", "bootstrap", "list", "read", "search"} {
		for _, cleanupStatus := range []string{"pass", "fail", "unknown"} {
			p := &plannedOwner{failAt: name, status: "fail", ids: ids, cleanupStatus: cleanupStatus}
			out := runReadPlan(context.Background(), p, false, false)
			want := "fail"
			if cleanupStatus == "unknown" {
				want = "unknown"
			}
			if out.Status != want || len(out.Steps) != 10 || p.calls[len(p.calls)-1] != "cleanup" || out.Steps[9].Status != cleanupStatus {
				t.Fatal("failed read did not retain and clean", name, cleanupStatus, out, p.calls)
			}
		}
		p := &plannedOwner{failAt: name, status: "unknown", ids: ids}
		out := runReadPlan(context.Background(), p, false, false)
		if out.Status != "unknown" || p.calls[len(p.calls)-1] != name {
			t.Fatal("unknown was repeated or cleaned", name, out, p.calls)
		}
	}
}

func TestPlanV2RecordsSkippedReadsAndDirectorySearchNotTested(t *testing.T) {
	ids := mustIDs(t, 2)
	p := &plannedOwner{failAt: "list", status: "fail", ids: ids}
	out := runReadPlan(context.Background(), p, false, false)
	var names []string
	for _, step := range out.Steps[7:9] {
		if step.Status != "not_tested" {
			t.Fatal("skipped read reported tested", step)
		}
		names = append(names, step.Name+"="+step.Operation)
	}
	if names[0] != "read="+ids.Read || names[1] != "search="+ids.Search || out.Steps[6].Name != "list" || out.Steps[9].Name != "cleanup" || len(out.Steps) != 10 {
		t.Fatal("skipped reads lost their identities", out.Steps)
	}
	p = &plannedOwner{ids: ids}
	out = runReadPlan(context.Background(), p, false, false)
	if out.Status != "partial" || len(out.Steps) != 14 || out.Steps[12].Name != "directory search" || out.Steps[12].Status != "not_tested" || out.Steps[13].Name != "git and hooks" {
		t.Fatal("version two limits misreported", out)
	}
}

func TestPlanV3DirectoryCheckPrecedesCleanupAndRetainsUnknown(t *testing.T) {
	ids := mustIDs(t, 3)
	if ids.DirectorySearch != ids.Run+"-st3-directory-search" {
		t.Fatal("invalid v3 IDs", ids)
	}
	for _, status := range []string{"pass", "fail", "unknown"} {
		p := &plannedOwner{failAt: "directory search", status: status, ids: ids}
		out := runReadPlan(context.Background(), p, true, false)
		if out.Steps[9].Name != "directory search" || out.Steps[9].Operation != ids.DirectorySearch || out.Steps[9].Status != status {
			t.Fatal("directory check lost", status, out)
		}
		switch status {
		case "pass":
			if out.Status != "partial" || len(out.Steps) != 14 || p.calls[10] != "cleanup" || out.Steps[13].Status != "not_tested" {
				t.Fatal("wrong v3 success ordering", out, p.calls)
			}
		case "fail":
			if out.Status != "fail" || len(out.Steps) != 11 || p.calls[len(p.calls)-1] != "cleanup" {
				t.Fatal("known failure did not clean once", out, p.calls)
			}
		case "unknown":
			if out.Status != "unknown" || len(out.Steps) != 10 || p.calls[len(p.calls)-1] != "directory search" {
				t.Fatal("unknown check repeated or cleaned", out, p.calls)
			}
		}
	}
}

func TestPlanRefusesAMissingOwnerOrEndedContext(t *testing.T) {
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	for name, run := range map[string]func() Report{
		"v1 owner":   func() Report { return runPlan(context.Background(), nil) },
		"v2 owner":   func() Report { return runReadPlan(context.Background(), nil, false, false) },
		"v1 context": func() Report { return runPlan(ended, &plannedOwner{}) },
		"v2 context": func() Report { return runReadPlan(ended, &plannedOwner{}, false, false) },
	} {
		if out := run(); out.Status != "unknown" || len(out.Steps) != 0 {
			t.Fatal("plan ran", name, out)
		}
	}
}

func newPlan(owner PlanOwner, version uint8) *plan {
	return &plan{gate: &sync.Mutex{}, owner: owner, version: version}
}

func TestPlanExecutionNeverRepeatsOriginalAttempt(t *testing.T) {
	owner := &blockingOwner{plannedOwner: &plannedOwner{}, entered: make(chan struct{}), release: make(chan struct{})}
	execution := newPlan(owner, 1)
	done := make(chan Report, 1)
	go func() { done <- execution.execute(context.Background()) }()
	<-owner.entered
	if out := execution.execute(context.Background()); out.Status != "unknown" || len(out.Steps) != 0 {
		t.Fatal("pending result invented", out)
	}
	close(owner.release)
	first := <-done
	if first.Status != "partial" || len(owner.calls) != 7 {
		t.Fatal("original incomplete", first)
	}
	first.Steps[0].Status = "tampered"
	again := execution.execute(context.Background())
	if again.Status != "partial" || again.Steps[0].Status != "pass" || len(owner.calls) != 7 {
		t.Fatal("replayed or aliased", again)
	}
}

func TestPlanExecutionSelectsItsVersion(t *testing.T) {
	for version, steps := range map[uint8]int{1: 9, 2: 14, 3: 14, 4: 15} {
		owner := &plannedOwner{ids: mustIDs(t, max(version, 2))}
		if out := newPlan(owner, version).execute(context.Background()); out.Status != "partial" || len(out.Steps) != steps {
			t.Fatal("wrong plan for version", version, out)
		}
	}
	if out := (*plan)(nil).execute(context.Background()); out.Status != "unknown" {
		t.Fatal("missing plan ran", out)
	}
}

func TestReportCopySharesNoStep(t *testing.T) {
	in := Report{Status: "partial", Steps: []Step{{Name: "scratch", Status: "pass"}}}
	out := in.Copy()
	out.Steps[0].Status = "tampered"
	if in.Steps[0].Status != "pass" || out.Status != "partial" {
		t.Fatal("copy aliased its steps")
	}
}

func TestReportOfDisclosesOnlyATerminalResult(t *testing.T) {
	binding := testBinding(1)
	if out := ReportOf(nil); out.Status != "unknown" {
		t.Fatal("missing parent disclosed", out)
	}
	prepared, _ := mutation.RestoreSelfTest(binding, mutation.Prepared, nil)
	if out := ReportOf(prepared); out.Status != "unknown" {
		t.Fatal("prepared parent disclosed", out)
	}
	result := mutation.SelfTestResult{Status: "failed", Steps: []mutation.SelfTestStep{{Name: "scratch", Status: "fail", Code: "CODE_REFUSED", Operation: original}}}
	failed, err := mutation.RestoreSelfTest(binding, mutation.Failed, &result)
	if err != nil {
		t.Fatal(err)
	}
	if out := ReportOf(failed); out.Status != "fail" || len(out.Steps) != 1 || out.Steps[0] != (Step{Name: "scratch", Status: "fail", Code: "CODE_REFUSED", Operation: original}) {
		t.Fatal("failed parent misreported", out)
	}
}
