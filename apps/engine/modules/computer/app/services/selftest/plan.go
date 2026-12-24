package selftest

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// Step is a bounded observation of one original attempt. A step may report
// failure or unknown, but never creates a replacement attempt.
type Step struct {
	Name, Status, Code, Operation              string
	Handle, CancelOperation, DescendantCleanup string
}

// Report is a plan's status and the steps it observed, in order.
type Report struct {
	Status string
	Steps  []Step
}

// Copy returns r with its own steps, so neither aliases the other.
func (r Report) Copy() Report {
	out := r
	out.Steps = append([]Step(nil), r.Steps...)
	return out
}

// ShellKind selects one read-only shell check.
type ShellKind uint8

// The shell checks a plan runs: a quick output check, a cancellation check
// and a Git availability check.
const (
	ShellQuick ShellKind = iota + 1
	ShellCancel
	ShellGitVersion
)

// PlanOwner performs each step of one original plan at most once; the plan
// calls each in its fixed order. IDs are the plan's operation identifiers,
// allocated before the first effect.
type PlanOwner interface {
	Create(context.Context) Step
	Write(context.Context) Step
	Edit(context.Context) Step
	Observe(context.Context) Step
	Cleanup(context.Context) Step
	Shell(context.Context, ShellKind) Step
	WorkspaceCheck(ctx context.Context, name, operation string) Step
	IDs() IDs
}

// plan is the one original execution of a plan version. A caller retains it
// for the lifetime of its original request; a repeated observation cannot
// start a second plan or repeat an effect. Its own Gate guards every field
// but owner and version.
type plan struct {
	gate              Gate
	owner             PlanOwner
	version           uint8
	started, finished bool
	result            Report
}

func (e *plan) execute(ctx context.Context) Report {
	if e == nil {
		return Report{Status: "unknown"}
	}
	e.gate.Lock()
	if e.started {
		out := Report{Status: "unknown"}
		if e.finished {
			out = e.result.Copy()
		}
		e.gate.Unlock()
		return out
	}
	e.started = true
	e.gate.Unlock()
	var out Report
	if e.version == 4 {
		out = runReadPlan(ctx, e.owner, true, true)
	} else if e.version == 3 {
		out = runReadPlan(ctx, e.owner, true, false)
	} else if e.version == 2 {
		out = runReadPlan(ctx, e.owner, false, false)
	} else {
		out = runPlan(ctx, e.owner)
	}
	e.gate.Lock()
	e.result, e.finished = out.Copy(), true
	e.gate.Unlock()
	return out.Copy()
}

// runReadPlan runs plan versions two to four: the file steps, the workspace
// read checks (the directory search from version three), cleanup, then the
// shell checks (Git availability from version four). A known read failure
// records every later read check not tested and cleans up once.
func runReadPlan(ctx context.Context, owner PlanOwner, directory, git bool) Report {
	report := Report{Status: "unknown"}
	if ctx == nil || ctx.Err() != nil || owner == nil {
		return report
	}
	ids := owner.IDs()
	steps := []func(context.Context) Step{
		owner.Create, owner.Write, owner.Edit, owner.Observe,
		func(ctx context.Context) Step { return owner.WorkspaceCheck(ctx, "catalogue", ids.Catalogue) },
		func(ctx context.Context) Step { return owner.WorkspaceCheck(ctx, "bootstrap", ids.Bootstrap) },
		func(ctx context.Context) Step { return owner.WorkspaceCheck(ctx, "list", ids.List) },
		func(ctx context.Context) Step { return owner.WorkspaceCheck(ctx, "read", ids.Read) },
		func(ctx context.Context) Step { return owner.WorkspaceCheck(ctx, "search", ids.Search) },
	}
	checks := []Step{{Name: "catalogue", Operation: ids.Catalogue}, {Name: "bootstrap", Operation: ids.Bootstrap}, {Name: "list", Operation: ids.List}, {Name: "read", Operation: ids.Read}, {Name: "search", Operation: ids.Search}}
	if directory {
		steps = append(steps, func(ctx context.Context) Step {
			return owner.WorkspaceCheck(ctx, "directory search", ids.DirectorySearch)
		})
		checks = append(checks, Step{Name: "directory search", Operation: ids.DirectorySearch})
	}
	steps = append(steps,
		owner.Cleanup,
		func(ctx context.Context) Step { return owner.Shell(ctx, ShellQuick) },
		func(ctx context.Context) Step { return owner.Shell(ctx, ShellCancel) },
	)
	if git {
		steps = append(steps, func(ctx context.Context) Step { return owner.Shell(ctx, ShellGitVersion) })
	}
	for index, step := range steps {
		if ctx.Err() != nil {
			return report
		}
		result := step(ctx)
		report.Steps = append(report.Steps, result)
		if result.Status != "pass" {
			if result.Status == "fail" {
				report.Status = "fail"
				if index >= 4 && index < 4+len(checks) && ctx.Err() == nil {
					for _, skipped := range checks[index-3:] {
						skipped.Status = "not_tested"
						report.Steps = append(report.Steps, skipped)
					}
					cleanup := owner.Cleanup(ctx)
					report.Steps = append(report.Steps, cleanup)
					if cleanup.Status == "unknown" {
						report.Status = "unknown"
					}
				}
			}
			return report
		}
	}
	if !directory {
		report.Steps = append(report.Steps, Step{Name: "directory search", Status: "not_tested"})
	}
	report.Steps = append(report.Steps, Step{Name: "git and hooks", Status: "not_tested"})
	report.Status = "partial"
	return report
}

// runPlan executes plan version one, each step at most once. All file
// effects and their cleanup finish before read-only process checks, so an
// unverified process descendant cannot authorize deletion of the fixture.
// Unknown and failures stop the plan and retain their original operation IDs.
func runPlan(ctx context.Context, owner PlanOwner) Report {
	report := Report{Status: "unknown"}
	if ctx == nil || ctx.Err() != nil || owner == nil {
		return report
	}
	steps := []func(context.Context) Step{
		owner.Create, owner.Write, owner.Edit, owner.Observe, owner.Cleanup,
		func(ctx context.Context) Step { return owner.Shell(ctx, ShellQuick) },
		func(ctx context.Context) Step { return owner.Shell(ctx, ShellCancel) },
	}
	for _, step := range steps {
		if ctx.Err() != nil {
			return report
		}
		result := step(ctx)
		report.Steps = append(report.Steps, result)
		if result.Status != "pass" {
			if result.Status == "fail" {
				report.Status = "fail"
			}
			return report
		}
	}
	// This plan does not yet exercise the workspace read/search catalogue or
	// Git/hook capabilities. A green subset is not a full diagnostic pass.
	report.Steps = append(report.Steps,
		Step{Name: "workspace reads", Status: "not_tested"},
		Step{Name: "git and hooks", Status: "not_tested"},
	)
	report.Status = "partial"
	return report
}

// ReportOf is the report a terminal durable parent discloses; a missing or
// Prepared parent, or one without a result, is unknown.
func ReportOf(record *mutation.SelfTestState) Report {
	out := Report{Status: "unknown"}
	if record == nil || record.Phase() == mutation.Prepared {
		return out
	}
	result := record.Result()
	if result == nil {
		return out
	}
	out.Status = result.Status
	if result.Status == "failed" {
		out.Status = "fail"
	}
	for _, step := range result.Steps {
		out.Steps = append(out.Steps, Step{Name: step.Name, Status: step.Status, Code: step.Code, Operation: step.Operation, Handle: step.Handle, CancelOperation: step.CancelOperation, DescendantCleanup: step.DescendantCleanup})
	}
	return out
}
