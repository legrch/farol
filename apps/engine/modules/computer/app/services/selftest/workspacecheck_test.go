package selftest

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/selftest"
)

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

func TestWorkspaceChecksDecideFromTheirFacts(t *testing.T) {
	h := newHarness(t, context.Background())
	ids := planIDs(t, 3)
	leaf := mutation.ScratchPath(original)
	for _, c := range []struct {
		name         string
		check        *client.SelfTestCheck
		err          error
		status, code string
		kind         selftest.CheckKind
		path         string
	}{
		{"catalogue", &client.SelfTestCheck{Match: true, MatchCode: mismatch}, nil, "pass", "", selftest.Catalogue, ""},
		{"catalogue", &client.SelfTestCheck{MatchCode: "WORKSPACE_PATH_REFUSED"}, nil, "fail", "WORKSPACE_PATH_REFUSED", selftest.Catalogue, ""},
		{"catalogue", nil, nil, "fail", mismatch, selftest.Catalogue, ""},
		{"bootstrap", &client.SelfTestCheck{Complete: true, WorkspaceID: "work", RelativeDirectory: "."}, nil, "pass", "", selftest.Bootstrap, "."},
		{"bootstrap", &client.SelfTestCheck{Complete: true, WorkspaceID: "other", RelativeDirectory: "."}, nil, "fail", mismatch, selftest.Bootstrap, "."},
		{"list", &client.SelfTestCheck{Entries: []string{"check.txt"}}, nil, "pass", "", selftest.List, leaf},
		{"list", &client.SelfTestCheck{Entries: []string{"check.txt"}, Truncated: true}, nil, "unknown", "SELF_TEST_SCAN_LIMITED", selftest.List, leaf},
		{"list", nil, &mutation.SelfTestFailure{Workspace: &mutation.SelfTestCode{Code: "AUTHORITY_CAPABILITY_DENIED", Retry: "never"}}, "fail", "AUTHORITY_CAPABILITY_DENIED", selftest.List, leaf},
		{"search", &client.SelfTestCheck{Matches: []client.SelfTestMatch{{Path: leaf + "/check.txt", Line: 1, Text: "Farol self-test verified"}}}, nil, "pass", "", selftest.Search, leaf + "/check.txt"},
		{"directory search", &client.SelfTestCheck{Matches: []client.SelfTestMatch{{Path: leaf + "/check.txt", Line: 1, Text: "Farol self-test verified"}}}, nil, "pass", "", selftest.Search, leaf},
		{"search", &client.SelfTestCheck{ScanLimited: true}, nil, "unknown", "SELF_TEST_SCAN_LIMITED", selftest.Search, leaf + "/check.txt"},
		{"search", &client.SelfTestCheck{Matches: []client.SelfTestMatch{{Path: leaf + "/check.txt", Line: 2, Text: "Farol self-test verified"}}}, nil, "fail", mismatch, selftest.Search, leaf + "/check.txt"},
		{"read", &client.SelfTestCheck{Text: FileAfter, Bytes: uint64(len(FileAfter)), SHA256: FileHash(FileAfter)}, nil, "pass", "", selftest.Read, leaf + "/check.txt"},
		{"read", &client.SelfTestCheck{Text: FileAfter, Bytes: uint64(len(FileAfter)), SHA256: FileHash(FileAfter), Paged: true}, nil, "fail", mismatch, selftest.Read, leaf + "/check.txt"},
		{"read", nil, errors.New("lost"), "unknown", "", selftest.Read, leaf + "/check.txt"},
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
