package selftest

import (
	"context"

	testplan "github.com/legrch/farol/apps/engine/modules/computer/domain/plan"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/selftest"
)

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
	Create(context.Context) selftest.Step
	Write(context.Context) selftest.Step
	Edit(context.Context) selftest.Step
	Observe(context.Context) selftest.Step
	Cleanup(context.Context) selftest.Step
	Shell(context.Context, ShellKind) selftest.Step
	WorkspaceCheck(ctx context.Context, name, operation string) selftest.Step
	IDs() testplan.IDs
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
	result            selftest.Report
}

func (e *plan) execute(ctx context.Context) selftest.Report {
	if e == nil {
		return selftest.Report{Status: "unknown"}
	}
	e.gate.Lock()
	if e.started {
		out := selftest.Report{Status: "unknown"}
		if e.finished {
			out = e.result.Copy()
		}
		e.gate.Unlock()
		return out
	}
	e.started = true
	e.gate.Unlock()
	var out selftest.Report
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
func runReadPlan(ctx context.Context, owner PlanOwner, directory, git bool) selftest.Report {
	report := selftest.Report{Status: "unknown"}
	if ctx == nil || ctx.Err() != nil || owner == nil {
		return report
	}
	ids := owner.IDs()
	steps := []func(context.Context) selftest.Step{
		owner.Create, owner.Write, owner.Edit, owner.Observe,
		func(ctx context.Context) selftest.Step { return owner.WorkspaceCheck(ctx, "catalogue", ids.Catalogue) },
		func(ctx context.Context) selftest.Step { return owner.WorkspaceCheck(ctx, "bootstrap", ids.Bootstrap) },
		func(ctx context.Context) selftest.Step { return owner.WorkspaceCheck(ctx, "list", ids.List) },
		func(ctx context.Context) selftest.Step { return owner.WorkspaceCheck(ctx, "read", ids.Read) },
		func(ctx context.Context) selftest.Step { return owner.WorkspaceCheck(ctx, "search", ids.Search) },
	}
	checks := []selftest.Step{{Name: "catalogue", Operation: ids.Catalogue}, {Name: "bootstrap", Operation: ids.Bootstrap}, {Name: "list", Operation: ids.List}, {Name: "read", Operation: ids.Read}, {Name: "search", Operation: ids.Search}}
	if directory {
		steps = append(steps, func(ctx context.Context) selftest.Step {
			return owner.WorkspaceCheck(ctx, "directory search", ids.DirectorySearch)
		})
		checks = append(checks, selftest.Step{Name: "directory search", Operation: ids.DirectorySearch})
	}
	steps = append(steps,
		owner.Cleanup,
		func(ctx context.Context) selftest.Step { return owner.Shell(ctx, ShellQuick) },
		func(ctx context.Context) selftest.Step { return owner.Shell(ctx, ShellCancel) },
	)
	if git {
		steps = append(steps, func(ctx context.Context) selftest.Step { return owner.Shell(ctx, ShellGitVersion) })
	}
	for index, step := range steps {
		if ctx.Err() != nil {
			return report
		}
		if !report.Add(step(ctx)) {
			if report.Status == "fail" && index >= 4 && index < 4+len(checks) && ctx.Err() == nil {
				report.Skip(checks[index-3:])
				report.Cleaned(owner.Cleanup(ctx))
			}
			return report
		}
	}
	report.Limit(true, directory)
	return report
}

// runPlan executes plan version one, each step at most once. All file
// effects and their cleanup finish before read-only process checks, so an
// unverified process descendant cannot authorize deletion of the fixture.
// Unknown and failures stop the plan and retain their original operation IDs.
func runPlan(ctx context.Context, owner PlanOwner) selftest.Report {
	report := selftest.Report{Status: "unknown"}
	if ctx == nil || ctx.Err() != nil || owner == nil {
		return report
	}
	steps := []func(context.Context) selftest.Step{
		owner.Create, owner.Write, owner.Edit, owner.Observe, owner.Cleanup,
		func(ctx context.Context) selftest.Step { return owner.Shell(ctx, ShellQuick) },
		func(ctx context.Context) selftest.Step { return owner.Shell(ctx, ShellCancel) },
	}
	for _, step := range steps {
		if ctx.Err() != nil {
			return report
		}
		if !report.Add(step(ctx)) {
			return report
		}
	}
	// This plan does not yet exercise the workspace read/search catalogue.
	report.Limit(false, false)
	return report
}
