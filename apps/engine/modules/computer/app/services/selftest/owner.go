package selftest

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	testplan "github.com/legrch/farol/apps/engine/modules/computer/domain/plan"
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
	Shell(kind ShellKind, workspace, operation, call, cancelOperation string) (shellProcess, error)
	// Bound reports the slot's workspace can serve kind over a run's
	// fixture custody.
	Bound(selftest.CheckKind) bool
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

// newPlanOwner returns the owner of one original plan's steps over its IDs,
// workspace and the steps of its connector slot. It performs no effect; each
// step decides its own status from its effect's outcome.
func (v *Service) newPlanOwner(ids testplan.IDs, workspace string, steps Steps) (PlanOwner, error) {
	if steps == nil {
		return nil, ErrUnavailable
	}
	return &planOwner{v: v, steps: steps, workspace: workspace, ids: ids}, nil
}

// planOwner performs each step of one plan at most once; the plan calls
// them in order, one at a time. run is the run Create opened.
type planOwner struct {
	v         *Service
	steps     Steps
	workspace string
	ids       testplan.IDs
	run       *Run
}

func (p *planOwner) IDs() testplan.IDs { return p.ids }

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
	expected, valid := testplan.DeriveIDs(p.ids.Run, version, p.v.valid)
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
		_, _ = ForRun(p.v, p.run).AbandonRun(context.Background(), AbandonRunCommand{})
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
	result := p.v.checkShell(ctx, process, kind, operation, cancel)
	step.Status, step.Code, step.Handle, step.CancelOperation, step.DescendantCleanup = result.Status, result.Code, result.Handle, result.CancelOperation, string(result.DescendantCleanup)
	if result.Handle == "" {
		return step
	}
	collection := p.v.shellCollection(operation)
	if collection == nil {
		step.Status = "unknown"
		return step
	}
	select {
	case <-ctx.Done():
		step.Status = "unknown"
		return step
	case <-collection:
	}
	if !p.v.shellSettled(operation) {
		step.Status = "unknown"
	}
	return step
}
