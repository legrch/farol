package boot

import (
	"context"
	"strconv"
	"sync"

	wire "github.com/legrch/farol/gen/desktop/v1"
	computerport "github.com/legrch/farol/modules/computer/app/port"
	mutationsvc "github.com/legrch/farol/modules/computer/app/services/mutation"
	selftestsvc "github.com/legrch/farol/modules/computer/app/services/selftest"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	state "github.com/legrch/farol/modules/computer/domain/mutation"
	accessrepo "github.com/legrch/farol/modules/computer/infra/repos/access"
)

// createSelfTestScratch accepts only an existing approved workspace and an
// owner-selected operation ID. It never accepts a path or renews authority.
// The private ledger and original journal own one attempt and its observation.
func (s *SettingsMutationIngress) createSelfTestScratch(ctx context.Context, operation, workspace string, publication wire.ComputerAuthorityPublication) (*mutationsvc.OwnerResponse, error) {
	return s.createSelfTestScratchForRun(ctx, nil, operation, workspace, publication)
}

func (s *SettingsMutationIngress) createSelfTestScratchForRun(ctx context.Context, run *selfTestRunLease, operation, workspace string, publication wire.ComputerAuthorityPublication) (*mutationsvc.OwnerResponse, error) {
	leaf := state.ScratchPath(operation)
	if s == nil || s.computer == nil || ctx == nil || ctx.Err() != nil || !state.ScratchLeaf(leaf) || !state.Identifier(workspace, 120) {
		return nil, mutationInvalid()
	}
	generation, err := strconv.ParseUint(publication.Generation, 10, 64)
	if err != nil || generation > state.MaxSafeInteger || strconv.FormatUint(generation, 10) != publication.Generation {
		return nil, mutationInvalid()
	}
	native, ok := s.dependencies.native.(selftestsvc.StagedNative)
	if !ok || native == nil {
		return nil, workspacect.StoreUnavailable()
	}
	call, err := s.selftest.BeginScratch(ctx, selftestsvc.BeginScratchCommand{Run: run, OperationID: operation, Workspace: workspace})
	if err != nil {
		return nil, workspacect.StoreUnavailable()
	}
	defer call.End()
	ctx = call.Context()
	if reserved, _ := s.selftest.ScratchReserved(ctx, selftestsvc.ScratchReservedQuery{Run: run}); reserved.Reserved {
		return nil, workspacect.StoreUnavailable()
	}
	if err := s.computer.refreshCurrentApproval(ctx); err != nil {
		return nil, err
	}
	current, err := s.computer.settingsAuthority(ctx, publication)
	if err != nil {
		return nil, err
	}
	// One critical section rechecks every exclusion and inserts the pending
	// record; the claim follows outside it. A refused claim is finished settled.
	attempt, _ := s.selftest.NewAttempt(ctx, selftestsvc.NewAttemptCommand{Workspace: workspace, Path: leaf, Generation: generation})
	admission, err := s.selftest.AdmitScratch(ctx, selftestsvc.AdmitScratchCommand{Run: run, OperationID: operation, Attempt: attempt.Attempt})
	if !admission.Admitted {
		return nil, workspacect.StoreUnavailable()
	}
	finish := func(service *mutationsvc.OwnerService, err error, settled, created bool) {
		var engine any
		if service != nil {
			engine = service
		}
		_, _ = s.selftest.FinishScratch(ctx, selftestsvc.FinishScratchCommand{OperationID: operation, Engine: engine, Failure: err, Settled: settled, Created: created})
	}
	if err != nil {
		finish(nil, err, true, false)
		return nil, err
	}
	var clock computerport.Clock = s.computer.clock
	if clock == nil {
		clock = accessrepo.Clock{}
	}
	staged, err := s.selftest.StageWorkspace(ctx, selftestsvc.StageWorkspaceCommand{OperationID: operation, Native: native, Hold: run != nil, Unavailable: workspacect.StoreUnavailable})
	if err != nil {
		finish(nil, workspacect.StoreUnavailable(), true, false)
		return nil, workspacect.StoreUnavailable()
	}
	stage := staged.Workspace
	service, err := mutationsvc.NewForOwnerExecution(ctx, s.selection(operation, generation), current, s.dependencies.repository, stage, s.dependencies.digester, &sync.Mutex{}, clock)
	if err != nil {
		finish(nil, err, true, false)
		return nil, err
	}
	result, err := service.CreateScratch(ctx, workspace)
	custody := stage.TakeCustody()
	settled := err == nil && result != nil && result.Publication == "durable" && (result.Phase == "completed" || result.Phase == "failed")
	if run != nil && settled && result.Phase == "completed" {
		if custody == nil || result.Receipt == nil {
			settled = false
			err = workspacect.StoreUnavailable()
		} else {
			_, _ = s.selftest.KeepScratchCustody(ctx, selftestsvc.KeepScratchCustodyCommand{Run: run, Custody: custody, Identity: result.Receipt.Directory})
			custody = nil
		}
	}
	if custody != nil {
		if closeErr := custody.Close(); closeErr != nil {
			settled = false
			err = workspacect.StoreUnavailable()
		}
	}
	finish(service, err, settled, settled && result.Phase == "completed")
	return result, err
}

// observeSelfTestScratch reads the original owner identity only. It does not
// allocate a new lease, alter the historical record or dispatch another effect.
func (s *SettingsMutationIngress) observeSelfTestScratch(ctx context.Context, operation, workspace string, generation uint64) (*mutationsvc.OwnerResponse, error) {
	if s == nil || s.computer == nil || ctx == nil || ctx.Err() != nil || !state.ScratchLeaf(state.ScratchPath(operation)) || !state.Identifier(workspace, 120) || generation > state.MaxSafeInteger {
		return nil, mutationInvalid()
	}
	read, _ := s.selftest.ReadScratch(ctx, selftestsvc.ReadScratchQuery{OperationID: operation, Workspace: workspace, Generation: generation})
	if read.Read == selftestsvc.ScratchCrossed {
		return nil, mutationInvalid()
	}
	if read.Read == selftestsvc.ScratchPending {
		return nil, workspacect.StoreUnavailable()
	}
	service, _ := read.Engine.(*mutationsvc.OwnerService)
	failure := read.Failure
	request := mutationsvc.OwnerObservation{WorkspaceID: workspace, RelativePath: state.ScratchPath(operation)}
	if service != nil {
		out, err := service.Observe(ctx, request)
		return checkedScratchObservation(operation, out, err)
	}
	if read.Read == selftestsvc.ScratchEnded {
		if failure != nil {
			return nil, failure
		}
		return nil, workspacect.StoreUnavailable()
	}
	observer, err := mutationsvc.NewOwnerObserver(s.selection(operation, generation), s.dependencies.repository)
	if err != nil {
		return nil, err
	}
	out, err := observer.Observe(ctx, request)
	return checkedScratchObservation(operation, out, err)
}

func checkedScratchObservation(operation string, out *mutationsvc.OwnerResponse, err error) (*mutationsvc.OwnerResponse, error) {
	if err != nil {
		return nil, err
	}
	if out == nil || !out.Scratch.Valid() || out.Scratch.RunID != operation || out.Scratch.Leaf != state.ScratchPath(operation) {
		return nil, mutationInvalid()
	}
	return out, nil
}
