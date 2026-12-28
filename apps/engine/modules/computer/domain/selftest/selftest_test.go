package selftest

import (
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

func TestReportCopySharesNoStep(t *testing.T) {
	in := Report{Status: "partial", Steps: []Step{{Name: "scratch", Status: "pass"}}}
	out := in.Copy()
	out.Steps[0].Status = "tampered"
	if in.Steps[0].Status != "pass" || out.Status != "partial" {
		t.Fatal("copy aliased its steps")
	}
}

func TestReportAddGoesOnOnlyAfterAPass(t *testing.T) {
	for status, want := range map[string]struct {
		on     bool
		report string
	}{
		"pass":    {true, "unknown"},
		"fail":    {false, "fail"},
		"unknown": {false, "unknown"},
		"":        {false, "unknown"},
	} {
		out := Report{Status: "unknown"}
		step := Step{Name: "write", Status: status}
		if on := out.Add(step); on != want.on || out.Status != want.report || !reflect.DeepEqual(out.Steps, []Step{step}) {
			t.Fatal(status, on, out)
		}
	}
}

func TestReportSkipKeepsIdentitiesAndTheirSource(t *testing.T) {
	checks := []Step{{Name: "read", Operation: "a"}, {Name: "search", Operation: "b"}}
	out := Report{Status: "fail"}
	out.Skip(checks)
	want := []Step{{Name: "read", Operation: "a", Status: "not_tested"}, {Name: "search", Operation: "b", Status: "not_tested"}}
	if out.Status != "fail" || !reflect.DeepEqual(out.Steps, want) || checks[0].Status != "" {
		t.Fatal(out, checks)
	}
}

func TestReportCleanedIsUnknownOnlyAfterAnUnknownCleanup(t *testing.T) {
	for status, want := range map[string]string{"pass": "fail", "fail": "fail", "unknown": "unknown"} {
		out := Report{Status: "fail"}
		out.Cleaned(Step{Name: "cleanup", Status: status})
		if out.Status != want || len(out.Steps) != 1 || out.Steps[0].Status != status {
			t.Fatal(status, out)
		}
	}
}

func TestReportLimitNamesWhatWasNotExercised(t *testing.T) {
	for name, c := range map[string]struct {
		reads, directory bool
		want             []string
	}{
		"no reads":            {false, false, []string{"workspace reads", "git and hooks"}},
		"no directory search": {true, false, []string{"directory search", "git and hooks"}},
		"all reads":           {true, true, []string{"git and hooks"}},
	} {
		out := Report{Status: "unknown"}
		out.Limit(c.reads, c.directory)
		var names []string
		for _, step := range out.Steps {
			if step != (Step{Name: step.Name, Status: "not_tested"}) {
				t.Fatal(name, step)
			}
			names = append(names, step.Name)
		}
		if out.Status != "partial" || !reflect.DeepEqual(names, c.want) {
			t.Fatal(name, out)
		}
	}
}

func TestReportOfDisclosesOnlyATerminalResult(t *testing.T) {
	const original = "835a913b-bc20-42c6-bf56-9b83852cde3c"
	binding := mutation.SelfTestBinding{Identity: mutation.Identity{OperationID: original, Scope: mutation.ScopeOwnerSettings, OwnerID: "owner", ProfileID: "profile", ComputerID: "computer"}, WorkspaceID: "work", ComputerGeneration: 7, Version: 1}
	if out := ReportOf(nil); out.Status != "unknown" {
		t.Fatal("missing parent disclosed", out)
	}
	prepared, err := mutation.RestoreSelfTest(binding, mutation.Prepared, nil)
	if err != nil {
		t.Fatal(err)
	}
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
