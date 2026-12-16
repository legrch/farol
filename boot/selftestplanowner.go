package boot

import (
	"context"
	"errors"

	mutationsvc "github.com/legrch/farol/modules/computer/app/services/mutation"
	selftestsvc "github.com/legrch/farol/modules/computer/app/services/selftest"

	mutationct "github.com/legrch/farol/modules/computer/contracts/mutation"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	connectordesktop "github.com/legrch/farol/modules/computer/desktop/connector"
	connectordomain "github.com/legrch/farol/modules/computer/domain/connector"
	state "github.com/legrch/farol/modules/computer/domain/mutation"
	"github.com/legrch/farol/transport/desktop"
)

// The plan versions' operation IDs, derived under the desktop ID syntax.
func selfTestIDsV1(run string) (selftestsvc.IDs, bool) {
	return selftestsvc.DeriveIDs(run, 1, desktop.ValidID)
}
func selfTestIDsV2(run string) (selftestsvc.IDs, bool) {
	return selftestsvc.DeriveIDs(run, 2, desktop.ValidID)
}
func selfTestIDsV3(run string) (selftestsvc.IDs, bool) {
	return selftestsvc.DeriveIDs(run, 3, desktop.ValidID)
}
func selfTestIDsV4(run string) (selftestsvc.IDs, bool) {
	return selftestsvc.DeriveIDs(run, 4, desktop.ValidID)
}

type connectorSelfTestPlan struct {
	connector   *computerConnector
	slot        *connectorSlot
	workspace   string
	publication connectordomain.Publication
	ids         selftestsvc.IDs
	run         *selfTestRunLease
}

func (p *connectorSelfTestPlan) IDs() selftestsvc.IDs { return p.ids }

func selfTestFailure(name, operation string, err error) selftestsvc.Step {
	step := selftestsvc.Step{Name: name, Status: "unknown", Operation: operation}
	var unsettled *mutationsvc.Unsettled
	if errors.As(err, &unsettled) {
		return step
	}
	var f *mutationct.Failure
	if errors.As(err, &f) && f != nil {
		step.Code = f.Code
		if f.Retry == "never" && f.Code != "WORKSPACE_MUTATION_OUTCOME_UNKNOWN" {
			step.Status = "fail"
		}
		return step
	}
	var workspace *workspacect.Failure
	if errors.As(err, &workspace) && workspace != nil {
		// This error also covers missing custody after a possible effect. Keep
		// UNKNOWN, including cold child records absent from the in-memory ledger.
		step.Code = workspace.Code
	}
	return step
}

func (p *connectorSelfTestPlan) Create(ctx context.Context) selftestsvc.Step {
	step := selftestsvc.Step{Name: "scratch", Status: "unknown", Operation: p.ids.Run}
	expectedIDs, validIDs := selfTestIDsV1(p.ids.Run)
	if p.ids.GitVersion != "" {
		expectedIDs, validIDs = selfTestIDsV4(p.ids.Run)
	} else if p.ids.DirectorySearch != "" {
		expectedIDs, validIDs = selfTestIDsV3(p.ids.Run)
	} else if p.ids.Catalogue != "" {
		expectedIDs, validIDs = selfTestIDsV2(p.ids.Run)
	}
	if p.connector == nil || p.connector.mutations == nil || p.slot == nil || p.slot.Attachment().guard == nil || p.slot.Publication() != p.publication || !validIDs || p.ids != expectedIDs || !state.Identifier(p.workspace, 120) {
		return step
	}
	execution := p.slot.Execution()
	if err := p.connector.checkMutationSlot(ctx, p.slot, execution); err != nil {
		return selfTestFailure(step.Name, step.Operation, err)
	}
	run, err := p.connector.mutations.beginSelfTestRun(ctx, p.ids.Run, p.workspace)
	if err != nil {
		return selfTestFailure(step.Name, step.Operation, err)
	}
	p.run = run
	out, err := p.connector.mutations.createSelfTestScratchForRun(ctx, run, p.ids.Run, p.workspace, connectordesktop.PublicationToWire(p.publication))
	if err != nil {
		_ = p.connector.mutations.abandonSelfTestRun(run)
		return selfTestFailure(step.Name, step.Operation, err)
	}
	if out != nil && out.Phase == "completed" && out.Publication == "durable" && out.Receipt != nil {
		step.Status = "pass"
	} else if out != nil && out.Phase == "failed" && out.Publication == "durable" {
		step.Status = "fail"
		if out.Failure != nil {
			step.Code = out.Failure.Code
		}
	}
	return step
}

func (p *connectorSelfTestPlan) mutation(ctx context.Context, name, operation, call string, edit bool) selftestsvc.Step {
	step := selftestsvc.Step{Name: name, Status: "unknown", Operation: operation}
	if p.run == nil {
		return step
	}
	out, err := p.connector.mutations.mutateFixture(ctx, p.run, p.connector, p.slot, operation, call, edit)
	if err != nil {
		return selfTestFailure(name, operation, err)
	}
	if out != nil && out.Publication == "durable" && out.Phase == "completed" {
		step.Status = "pass"
	} else if out != nil && out.Publication == "durable" && out.Phase == "failed" {
		step.Status = "fail"
		if out.Failure != nil {
			step.Code = out.Failure.Code
		}
	}
	return step
}
func (p *connectorSelfTestPlan) Write(ctx context.Context) selftestsvc.Step {
	return p.mutation(ctx, "write", p.ids.Write, p.ids.WriteCall, false)
}
func (p *connectorSelfTestPlan) Edit(ctx context.Context) selftestsvc.Step {
	return p.mutation(ctx, "edit", p.ids.Edit, p.ids.EditCall, true)
}

func (p *connectorSelfTestPlan) Observe(ctx context.Context) selftestsvc.Step {
	step := selftestsvc.Step{Name: "mutation read", Status: "unknown", Operation: p.ids.Edit}
	if p.run == nil {
		return step
	}
	out, err := p.connector.observeMutation(ctx, p.slot, p.ids.Edit, mutationct.ConnectorObservation{WorkspaceID: p.workspace, RelativePath: state.ScratchPath(p.ids.Run) + "/check.txt"})
	if err != nil {
		return selfTestFailure(step.Name, step.Operation, err)
	}
	if out != nil && out.OperationID == p.ids.Edit && out.Phase == "completed" && out.Publication == "durable" && out.Receipt != nil && out.Receipt.AfterSHA256 == selfTestFileHash(selfTestFileAfter) {
		step.Status = "pass"
	}
	return step
}

func (p *connectorSelfTestPlan) Cleanup(ctx context.Context) selftestsvc.Step {
	step := selftestsvc.Step{Name: "cleanup", Status: "unknown", Operation: p.ids.Run}
	if p.run == nil {
		return step
	}
	out, err := p.connector.mutations.cleanupSelfTestScratchForRun(ctx, p.run, connectordesktop.PublicationToWire(p.publication))
	if err != nil {
		return selfTestFailure(step.Name, step.Operation, err)
	}
	if out != nil && out.Phase == "completed" && out.Publication == "durable" {
		step.Status = "pass"
	} else if out != nil && out.Phase == "failed" && out.Publication == "durable" {
		step.Status = "fail"
		if out.Failure != nil {
			step.Code = out.Failure.Code
		}
	}
	return step
}

func (p *connectorSelfTestPlan) Shell(ctx context.Context, kind selftestsvc.ShellKind) selftestsvc.Step {
	name, operation, call, cancel := "shell", p.ids.Quick, p.ids.QuickCall, p.ids.QuickCancel
	if kind == selftestsvc.ShellCancel {
		name, operation, call, cancel = "shell cancel", p.ids.Cancel, p.ids.CancelCall, p.ids.CancelOperation
	} else if kind == selftestsvc.ShellGitVersion {
		name, operation, call, cancel = "git availability", p.ids.GitVersion, p.ids.GitVersionCall, p.ids.GitVersionCancel
	}
	step := selftestsvc.Step{Name: name, Status: "unknown", Operation: operation}
	check, err := newSelfTestShell(p.connector, p.slot, p.workspace, operation, call, cancel, kind)
	if err != nil {
		return step
	}
	result := check.check(ctx)
	step.Status, step.Code, step.Handle, step.CancelOperation, step.DescendantCleanup = result.Status, result.Code, result.Handle, result.CancelOperation, string(result.DescendantCleanup)
	if result.Handle == "" {
		return step
	}
	ledger := p.connector.mutations
	collection, _ := ledger.selftest.ShellCollection(ctx, selftestsvc.ShellCollectionQuery{OperationID: operation})
	done := collection.Done
	if done == nil {
		step.Status = "unknown"
		return step
	}
	select {
	case <-ctx.Done():
		step.Status = "unknown"
		return step
	case <-done:
	}
	read, _ := ledger.selftest.ShellSettled(ctx, selftestsvc.ShellSettledQuery{OperationID: operation})
	settled := read.Settled
	if !settled {
		step.Status = "unknown"
	}
	return step
}
