package selftest

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/selftest"
)

// Steps are the effects of one plan on the live connector slot it was
// selected on. Each returns its error classified as a *mutation.SelfTestFailure
// or a *ShellFailure; any other error is an unknown outcome. None decides
// a step's status: the plan owner does.
type Steps interface {
	// Selected reports the slot still guarded and under the plan's
	// publication.
	Selected() bool
	// Routed reports the slot has an execution route.
	Routed() bool
	// Confirm confirms the slot's current execution is still the live one.
	Confirm(context.Context) error
	// Unavailable is the workspace store's refusal, classified.
	Unavailable() error
	// CreateScratch creates the run's scratch directory, once.
	CreateScratch(ctx context.Context, run *Run, operation, workspace string) (*selftest.Outcome, error)
	// Mutate writes or edits the run's fixture file as operation, once.
	Mutate(ctx context.Context, run *Run, operation, call string, edit bool) (*selftest.Outcome, error)
	// Observe reads operation's durable outcome for path.
	Observe(ctx context.Context, operation, workspace, path string) (*selftest.Outcome, error)
	// Cleanup removes the run's fixture, once.
	Cleanup(ctx context.Context, run *Run) (*selftest.Outcome, error)
	// Shell is the foreground process of one shell check.
	Shell(kind ShellKind, workspace, operation, call, cancelOperation string) (ShellProcess, error)
	// Bound reports the slot's workspace can serve kind over a run's
	// fixture custody.
	Bound(client.SelfTestCheckKind) bool
	// Check makes one workspace check's connector call.
	Check(context.Context, client.SelfTestCheckInput) (*client.SelfTestCheck, error)
}

// The fixture file a plan writes and then edits.
const (
	FileBefore = "Farol self-test\n"
	FileAfter  = "Farol self-test verified\n"
)

// mismatch is the code of a check whose result is not the fixture's.
const mismatch = "SELF_TEST_RESULT_MISMATCH"

// NewPlanOwnerCommand selects the plan owner of one original plan over its
// IDs, workspace and the steps of its connector slot.
type NewPlanOwnerCommand struct {
	IDs       IDs
	Workspace string
	Steps     Steps
}

// NewPlanOwnerResult is the plan owner.
type NewPlanOwnerResult struct{ Owner PlanOwner }

// NewPlanOwner returns the owner of one plan's steps. It performs no
// effect; each step decides its own status from its effect's outcome.
func (v *Service) NewPlanOwner(_ context.Context, cmd NewPlanOwnerCommand) (*NewPlanOwnerResult, error) {
	if cmd.Steps == nil {
		return nil, ErrUnavailable
	}
	return &NewPlanOwnerResult{Owner: &planOwner{v: v, steps: cmd.Steps, workspace: cmd.Workspace, ids: cmd.IDs}}, nil
}

// planOwner performs each step of one plan at most once; the plan calls
// them in order, one at a time. run is the run Create opened.
type planOwner struct {
	v         *Service
	steps     Steps
	workspace string
	ids       IDs
	run       *Run
}

func (p *planOwner) IDs() IDs { return p.ids }

// failed is the step an effect's error leaves. An unsettled mutation and an
// unclassified error are unknown; a mutation failure that is never retried
// and not itself an unknown outcome fails; a workspace failure keeps its
// code, unknown, since it also covers missing custody after a possible
// effect.
func failed(name, operation string, err error) selftest.Step {
	step := selftest.Step{Name: name, Status: "unknown", Operation: operation}
	var f *mutation.SelfTestFailure
	if !errors.As(err, &f) || f == nil || f.Unsettled {
		return step
	}
	if f.Mutation != nil {
		step.Code = f.Mutation.Code
		if f.Mutation.Retry == "never" && f.Mutation.Code != "WORKSPACE_MUTATION_OUTCOME_UNKNOWN" {
			step.Status = "fail"
		}
		return step
	}
	if f.Workspace != nil {
		step.Code = f.Workspace.Code
	}
	return step
}

// durable sets a step from a durable outcome: pass on completion when ok,
// fail with the recorded code on a durable failure, unknown otherwise.
func durable(step selftest.Step, out *selftest.Outcome, ok bool) selftest.Step {
	if out != nil && out.Phase == "completed" && out.Publication == "durable" && ok {
		step.Status = "pass"
	} else if out != nil && out.Phase == "failed" && out.Publication == "durable" {
		step.Status = "fail"
		step.Code = out.FailureCode
	}
	return step
}

func (p *planOwner) Create(ctx context.Context) selftest.Step {
	step := selftest.Step{Name: "scratch", Status: "unknown", Operation: p.ids.Run}
	version := uint8(1)
	if p.ids.GitVersion != "" {
		version = 4
	} else if p.ids.DirectorySearch != "" {
		version = 3
	} else if p.ids.Catalogue != "" {
		version = 2
	}
	expected, valid := DeriveIDs(p.ids.Run, version, p.v.valid)
	if !p.steps.Selected() || !valid || p.ids != expected || !mutation.Identifier(p.workspace, 120) {
		return step
	}
	if err := p.steps.Confirm(ctx); err != nil {
		return failed(step.Name, step.Operation, err)
	}
	begun, err := p.v.BeginRun(ctx, BeginRunCommand{OperationID: p.ids.Run, Workspace: p.workspace})
	if err != nil {
		return failed(step.Name, step.Operation, p.steps.Unavailable())
	}
	p.run = begun.Run
	out, err := p.steps.CreateScratch(ctx, p.run, p.ids.Run, p.workspace)
	if err != nil {
		_, _ = p.v.AbandonRun(context.Background(), AbandonRunCommand{Run: p.run})
		return failed(step.Name, step.Operation, err)
	}
	return durable(step, out, out != nil && out.Receipt)
}

func (p *planOwner) mutate(ctx context.Context, name, operation, call string, edit bool) selftest.Step {
	step := selftest.Step{Name: name, Status: "unknown", Operation: operation}
	if p.run == nil {
		return step
	}
	out, err := p.steps.Mutate(ctx, p.run, operation, call, edit)
	if err != nil {
		return failed(name, operation, err)
	}
	return durable(step, out, true)
}

func (p *planOwner) Write(ctx context.Context) selftest.Step {
	return p.mutate(ctx, "write", p.ids.Write, p.ids.WriteCall, false)
}

func (p *planOwner) Edit(ctx context.Context) selftest.Step {
	return p.mutate(ctx, "edit", p.ids.Edit, p.ids.EditCall, true)
}

func (p *planOwner) Observe(ctx context.Context) selftest.Step {
	step := selftest.Step{Name: "mutation read", Status: "unknown", Operation: p.ids.Edit}
	if p.run == nil {
		return step
	}
	out, err := p.steps.Observe(ctx, p.ids.Edit, p.workspace, mutation.ScratchPath(p.ids.Run)+"/check.txt")
	if err != nil {
		return failed(step.Name, step.Operation, err)
	}
	if out != nil && out.OperationID == p.ids.Edit && out.Phase == "completed" && out.Publication == "durable" && out.Receipt && out.AfterSHA256 == FileHash(FileAfter) {
		step.Status = "pass"
	}
	return step
}

func (p *planOwner) Cleanup(ctx context.Context) selftest.Step {
	step := selftest.Step{Name: "cleanup", Status: "unknown", Operation: p.ids.Run}
	if p.run == nil {
		return step
	}
	out, err := p.steps.Cleanup(ctx, p.run)
	if err != nil {
		return failed(step.Name, step.Operation, err)
	}
	return durable(step, out, true)
}

// Shell runs one shell check of the plan's connector, then joins its
// process collection: a check whose process is not settled is unknown.
func (p *planOwner) Shell(ctx context.Context, kind ShellKind) selftest.Step {
	name, operation, call, cancel := "shell", p.ids.Quick, p.ids.QuickCall, p.ids.QuickCancel
	if kind == ShellCancel {
		name, operation, call, cancel = "shell cancel", p.ids.Cancel, p.ids.CancelCall, p.ids.CancelOperation
	} else if kind == ShellGitVersion {
		name, operation, call, cancel = "git availability", p.ids.GitVersion, p.ids.GitVersionCall, p.ids.GitVersionCancel
	}
	step := selftest.Step{Name: name, Status: "unknown", Operation: operation}
	if !p.v.valid(p.workspace) || !p.v.valid(operation) || !p.v.valid(call) || !p.v.valid(cancel) || operation == cancel || (kind != ShellQuick && kind != ShellCancel && kind != ShellGitVersion) {
		return step
	}
	process, err := p.steps.Shell(kind, p.workspace, operation, call, cancel)
	if err != nil || process == nil {
		return step
	}
	result, _ := p.v.CheckShell(ctx, CheckShellCommand{Process: process, Kind: kind, Operation: operation, CancelOperation: cancel})
	step.Status, step.Code, step.Handle, step.CancelOperation, step.DescendantCleanup = result.Status, result.Code, result.Handle, result.CancelOperation, string(result.DescendantCleanup)
	if result.Handle == "" {
		return step
	}
	collection, _ := p.v.ShellCollection(ctx, ShellCollectionQuery{OperationID: operation})
	if collection.Done == nil {
		step.Status = "unknown"
		return step
	}
	select {
	case <-ctx.Done():
		step.Status = "unknown"
		return step
	case <-collection.Done:
	}
	if settled, _ := p.v.ShellSettled(ctx, ShellSettledQuery{OperationID: operation}); !settled.Settled {
		step.Status = "unknown"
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
	read, err := p.v.BeginRead(ctx, BeginReadCommand{Run: run, EditHash: FileHash(FileAfter)})
	if err != nil {
		return step
	}
	defer read.End()
	ctx = read.Context()
	if err := p.steps.Confirm(ctx); err != nil {
		return readFailed(name, call, err)
	}
	leaf := mutation.ScratchPath(p.ids.Run)
	request := client.SelfTestCheckInput{CallID: call, WorkspaceID: p.workspace, Mismatch: mismatch, Binding: read.Binding}
	switch name {
	case "catalogue":
		request.Kind = client.SelfTestCatalogue
	case "bootstrap":
		request.Kind, request.RelativePath = client.SelfTestBootstrap, "."
	case "list":
		request.Kind, request.RelativePath = client.SelfTestList, leaf
	case "search", "directory search":
		// The directory variant traverses only the retained fixture; neither
		// variant proves nested traversal or ordinary ignore-rule behavior.
		request.Kind, request.RelativePath, request.Pattern = client.SelfTestSearch, leaf+"/check.txt", "Farol self-test verified"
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
	case client.SelfTestCatalogue:
		// A refused entry is the catalogue's report that this very folder
		// cannot be opened; it is not a match and reports its refusal code.
		match, code = out.Match, out.MatchCode
	case client.SelfTestBootstrap:
		match = out.Complete && out.WorkspaceID == p.workspace && out.RelativeDirectory == "."
	case client.SelfTestList:
		if out.Truncated {
			step.Code = "SELF_TEST_SCAN_LIMITED"
			return step
		}
		match = len(out.Entries) == 1 && out.Entries[0] == "check.txt"
	case client.SelfTestSearch:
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

// read reads the run's fixture file through the pinned scratch custody.
// Ordinary read admission and final disclosure remain with the connector.
func (p *planOwner) read(ctx context.Context, call string) selftest.Step {
	step := selftest.Step{Name: "read", Operation: call, Status: "unknown"}
	run := p.run
	if !p.steps.Bound(client.SelfTestRead) {
		return readFailed(step.Name, call, p.steps.Unavailable())
	}
	read, err := p.v.BeginRead(ctx, BeginReadCommand{Run: run, EditHash: FileHash(FileAfter)})
	if err != nil {
		return readFailed(step.Name, call, p.steps.Unavailable())
	}
	defer read.End()
	bounded := read.Context()
	if err := p.steps.Confirm(bounded); err != nil {
		return readFailed(step.Name, call, err)
	}
	out, err := p.steps.Check(bounded, client.SelfTestCheckInput{Kind: client.SelfTestRead, CallID: call, WorkspaceID: run.Workspace(), RelativePath: mutation.ScratchPath(run.Operation()) + "/check.txt", Binding: read.Binding})
	if err != nil {
		return readFailed(step.Name, call, err)
	}
	if out != nil && out.Text == FileAfter && out.Bytes == uint64(len(FileAfter)) && out.SHA256 == FileHash(FileAfter) && !out.Paged {
		step.Status = "pass"
	} else {
		step.Status, step.Code = "fail", mismatch
	}
	return step
}
