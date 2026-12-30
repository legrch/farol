package selftest

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/selftest"
)

// WorkspaceCheck performs one ordinary connector call over the run's
// retained fixture and keeps only its content-free outcome. Bootstrap
// instruction text and search matches are neither stored nor exposed. The
// call borrows the run's custody inside its fence and ends with the run.
func (p *planOwner) WorkspaceCheck(ctx context.Context, name, call string) selftest.Step {
	step := selftest.Step{Name: name, Operation: call, Status: "unknown"}
	if p.run == nil || !p.steps.Routed() || ctx == nil || ctx.Err() != nil || !p.v.valid(call) {
		return step
	}
	if name == "read" {
		return p.read(ctx, call)
	}
	run := p.run
	if run.Operation() != p.ids.Run || run.Workspace() != p.workspace {
		return step
	}
	read, binding, err := p.v.beginRead(ctx, run, fileHash(fileAfter))
	if err != nil {
		return step
	}
	defer read.End()
	ctx = read.Context()
	if err := p.steps.Confirm(ctx); err != nil {
		return readFailed(name, call, err)
	}
	leaf := mutation.ScratchPath(p.ids.Run)
	request := client.SelfTestCheckInput{CallID: call, WorkspaceID: p.workspace, Mismatch: mismatch, Binding: binding}
	switch name {
	case "catalogue":
		request.Kind = selftest.Catalogue
	case "bootstrap":
		request.Kind, request.RelativePath = selftest.Bootstrap, "."
	case "list":
		request.Kind, request.RelativePath = selftest.List, leaf
	case "search", "directory search":
		// The directory variant traverses only the retained fixture; neither
		// variant proves nested traversal or ordinary ignore-rule behavior.
		request.Kind, request.RelativePath, request.Pattern = selftest.Search, leaf+"/check.txt", "Farol self-test verified"
		if name == "directory search" {
			request.RelativePath = leaf
		}
	default:
		return step
	}
	out, err := p.steps.Check(ctx, request)
	if err != nil {
		return readFailed(name, call, err)
	}
	if out == nil {
		out = &client.SelfTestCheck{MatchCode: mismatch}
	}
	match, code := false, mismatch
	switch request.Kind {
	case selftest.Catalogue:
		// A refused entry is the catalogue's report that this very folder
		// cannot be opened; it is not a match and reports its refusal code.
		match, code = out.Match, out.MatchCode
	case selftest.Bootstrap:
		match = out.Complete && out.WorkspaceID == p.workspace && out.RelativeDirectory == "."
	case selftest.List:
		if out.Truncated {
			step.Code = "SELF_TEST_SCAN_LIMITED"
			return step
		}
		match = len(out.Entries) == 1 && out.Entries[0] == "check.txt"
	case selftest.Search:
		if out.ResultLimited || out.ScanLimited {
			step.Code = "SELF_TEST_SCAN_LIMITED"
			return step
		}
		match = len(out.Matches) == 1 && out.Matches[0].Path == leaf+"/check.txt" && out.Matches[0].Line == 1 && out.Matches[0].Text == "Farol self-test verified" && !out.Matches[0].Truncated
	}
	if match {
		step.Status = "pass"
	} else {
		step.Status, step.Code = "fail", code
	}
	return step
}

// readFailed is the step a workspace check's error leaves: a workspace
// failure that is never retried and names a refused path, capability or
// file fails with its code; anything else is unknown.
func readFailed(name, operation string, err error) selftest.Step {
	step := selftest.Step{Name: name, Operation: operation, Status: "unknown"}
	var f *mutation.SelfTestFailure
	if errors.As(err, &f) && f != nil && f.Workspace != nil && f.Workspace.Retry == "never" {
		switch f.Workspace.Code {
		case "AUTHORITY_CAPABILITY_DENIED", "AUTHORITY_PATH_DENIED", "WORKSPACE_PATH_REFUSED", "WORKSPACE_NOT_FOUND", "WORKSPACE_NOT_A_FILE", "WORKSPACE_FILE_TOO_LARGE", "WORKSPACE_NOT_TEXT":
			step.Status, step.Code = "fail", f.Workspace.Code
		}
	}
	return step
}

// read reads the run's fixture file through the pinned scratch custody.
// Ordinary read admission and final disclosure remain with the connector.
func (p *planOwner) read(ctx context.Context, call string) selftest.Step {
	step := selftest.Step{Name: "read", Operation: call, Status: "unknown"}
	run := p.run
	if !p.steps.Bound(selftest.Read) {
		return readFailed(step.Name, call, p.steps.Unavailable())
	}
	read, binding, err := p.v.beginRead(ctx, run, fileHash(fileAfter))
	if err != nil {
		return readFailed(step.Name, call, p.steps.Unavailable())
	}
	defer read.End()
	bounded := read.Context()
	if err := p.steps.Confirm(bounded); err != nil {
		return readFailed(step.Name, call, err)
	}
	out, err := p.steps.Check(bounded, client.SelfTestCheckInput{Kind: selftest.Read, CallID: call, WorkspaceID: run.Workspace(), RelativePath: mutation.ScratchPath(run.Operation()) + "/check.txt", Binding: binding})
	if err != nil {
		return readFailed(step.Name, call, err)
	}
	if out != nil && out.Text == fileAfter && out.Bytes == uint64(len(fileAfter)) && out.SHA256 == fileHash(fileAfter) && !out.Paged {
		step.Status = "pass"
	} else {
		step.Status, step.Code = "fail", mismatch
	}
	return step
}
