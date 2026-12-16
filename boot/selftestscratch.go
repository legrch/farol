package boot

import (
	"context"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/port"
	mutationsvc "github.com/legrch/farol/modules/computer/app/services/mutation"
	selftestsvc "github.com/legrch/farol/modules/computer/app/services/selftest"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
)

// createSelfTestScratch accepts only an existing approved workspace and an
// owner-selected operation ID. It never accepts a path or renews authority.
// The private ledger and original journal own one attempt and its observation.
func (s *SettingsMutationIngress) createSelfTestScratch(ctx context.Context, operation, workspace string, publication wire.ComputerAuthorityPublication) (*mutationsvc.OwnerResponse, error) {
	return s.createSelfTestScratchForRun(ctx, nil, operation, workspace, publication)
}

// createSelfTestScratchForRun wires the self-test service's scratch creation
// to the staged native workspace and the ordinary owner engine under the
// current approval.
func (s *SettingsMutationIngress) createSelfTestScratchForRun(ctx context.Context, run *selfTestRunLease, operation, workspace string, publication wire.ComputerAuthorityPublication) (*mutationsvc.OwnerResponse, error) {
	if s == nil || s.computer == nil {
		return nil, mutationInvalid()
	}
	native, _ := s.dependencies.native.(selftestsvc.StagedNative)
	out, err := s.selftest.CreateScratch(ctx, selftestsvc.CreateScratchCommand{Run: run, OperationID: operation, Workspace: workspace, Generation: publication.Generation,
		Native: native, Invalid: mutationInvalid, Unavailable: workspacect.StoreUnavailable,
		Authorize: func(ctx context.Context) (selftestsvc.ScratchEngines, error) {
			engines, err := s.ownerAuthority(ctx, operation, publication)
			if err != nil {
				return nil, err
			}
			return func(ctx context.Context, generation uint64, native port.MutableWorkspace) (*selftestsvc.ScratchEngine, error) {
				service, err := engines(ctx, generation, native)
				if err != nil {
					return nil, err
				}
				return &selftestsvc.ScratchEngine{
					Create: func(ctx context.Context, workspace string) (*selftestsvc.ScratchOutcome, error) {
						return scratchOutcome(service.CreateScratch(ctx, workspace))
					},
					Observe: func(ctx context.Context, workspace, path string) (*selftestsvc.ScratchOutcome, error) {
						return scratchOutcome(service.Observe(ctx, mutationsvc.OwnerObservation{WorkspaceID: workspace, RelativePath: path}))
					}}, nil
			}, nil
		}})
	if out == nil {
		return nil, err
	}
	return ownerResponse(out.Outcome), err
}

// observeSelfTestScratch reads the original owner identity only. It does not
// allocate a new lease, alter the historical record or dispatch another effect.
func (s *SettingsMutationIngress) observeSelfTestScratch(ctx context.Context, operation, workspace string, generation uint64) (*mutationsvc.OwnerResponse, error) {
	if s == nil || s.computer == nil {
		return nil, mutationInvalid()
	}
	out, err := s.selftest.ObserveScratch(ctx, selftestsvc.ObserveScratchQuery{OperationID: operation, Workspace: workspace, Generation: generation,
		Invalid: mutationInvalid, Unavailable: workspacect.StoreUnavailable,
		Observer: func(ctx context.Context, workspace, path string) (*selftestsvc.ScratchOutcome, error) {
			observer, err := mutationsvc.NewOwnerObserver(s.selection(operation, generation), s.dependencies.repository)
			if err != nil {
				return nil, err
			}
			return scratchOutcome(observer.Observe(ctx, mutationsvc.OwnerObservation{WorkspaceID: workspace, RelativePath: path}))
		}})
	if err != nil {
		return nil, err
	}
	return ownerResponse(out.Outcome), nil
}

// scratchOutcome is the owner engine's response as the service reads it.
func scratchOutcome(out *mutationsvc.OwnerResponse, err error) (*selftestsvc.ScratchOutcome, error) {
	if out == nil {
		return nil, err
	}
	outcome := &selftestsvc.ScratchOutcome{Phase: out.Phase, Publication: out.Publication, Receipt: out.Receipt != nil, Scratch: out.Scratch, Response: out}
	if out.Receipt != nil {
		outcome.Directory = out.Receipt.Directory
	}
	return outcome, err
}

// ownerResponse is the owner engine's own response an outcome carries.
func ownerResponse(out *selftestsvc.ScratchOutcome) *mutationsvc.OwnerResponse {
	if out == nil {
		return nil
	}
	response, _ := out.Response.(*mutationsvc.OwnerResponse)
	return response
}
