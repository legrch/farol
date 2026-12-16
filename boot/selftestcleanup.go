package boot

import (
	"context"
	"sync"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/port"
	mutationsvc "github.com/legrch/farol/modules/computer/app/services/mutation"
	selftestsvc "github.com/legrch/farol/modules/computer/app/services/selftest"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	state "github.com/legrch/farol/modules/computer/domain/mutation"
	accessrepo "github.com/legrch/farol/modules/computer/infra/repos/access"
)

// cleanupSelfTestScratchForRun wires the self-test service's cleanup of run
// to the native removals, the repository and the ordinary owner engine under
// the current approval.
func (s *SettingsMutationIngress) cleanupSelfTestScratchForRun(ctx context.Context, run *selfTestRunLease, publication wire.ComputerAuthorityPublication) (*mutationsvc.ScratchCleanupResponse, error) {
	if s == nil || s.computer == nil {
		return nil, workspacect.StoreUnavailable()
	}
	native, _ := s.dependencies.native.(port.ScratchCleanupWorkspace)
	fileNative, _ := s.dependencies.native.(port.ScratchFileCleanupWorkspace)
	out, err := s.selftest.CleanupScratch(ctx, selftestsvc.CleanupScratchCommand{Run: run, Generation: publication.Generation,
		Owner:  selftestsvc.Owner{OwnerID: s.computer.ownerID, ProfileID: s.computer.peer.ProfileId, ComputerID: s.computer.computerID},
		Native: native, FileNative: fileNative, Load: func(ctx context.Context, id state.Identity) (*state.State, error) {
			return s.dependencies.repository.Load(ctx, id)
		}, Invalid: mutationInvalid, Unavailable: workspacect.StoreUnavailable,
		Engine: func(ctx context.Context, generation uint64) (*selftestsvc.CleanupEngine, error) {
			engines, err := s.ownerAuthority(ctx, run.Operation(), publication)
			if err != nil {
				return nil, err
			}
			service, err := engines(ctx, generation, s.dependencies.native)
			if err != nil {
				return nil, err
			}
			return &selftestsvc.CleanupEngine{
				Scratch: func(ctx context.Context, workspace string, worker port.ScratchCleanupWorkspace) (*selftestsvc.CleanupOutcome, error) {
					return cleanupOutcome(service.CleanupScratch(ctx, workspace, worker))
				},
				File: func(ctx context.Context, workspace string, inventory state.ScratchFileInventory, directory port.ScratchDirectoryCustody, file port.ScratchFileCustody, worker port.ScratchFileCleanupWorkspace) (*selftestsvc.CleanupOutcome, error) {
					return cleanupOutcome(service.CleanupScratchFile(ctx, workspace, inventory, directory, file, worker))
				}}, nil
		}})
	if out == nil || out.Response == nil {
		return nil, err
	}
	response, _ := out.Response.Response.(*mutationsvc.ScratchCleanupResponse)
	return response, err
}

// ownerAuthority refreshes the current approval and resolves the settings
// authority of publication, then returns the factory of the ordinary owner
// engine of operation under that authority.
func (s *SettingsMutationIngress) ownerAuthority(ctx context.Context, operation string, publication wire.ComputerAuthorityPublication) (func(context.Context, uint64, port.MutableWorkspace) (*mutationsvc.OwnerService, error), error) {
	if err := s.computer.refreshCurrentApproval(ctx); err != nil {
		return nil, err
	}
	current, err := s.computer.settingsAuthority(ctx, publication)
	if err != nil {
		return nil, err
	}
	var clock port.Clock = s.computer.clock
	if clock == nil {
		clock = accessrepo.Clock{}
	}
	return func(ctx context.Context, generation uint64, native port.MutableWorkspace) (*mutationsvc.OwnerService, error) {
		return mutationsvc.NewForOwnerExecution(ctx, s.selection(operation, generation), current, s.dependencies.repository, native, s.dependencies.digester, &sync.Mutex{}, clock)
	}, nil
}

// cleanupResponse is the engine's cleanup response as the service reads it.
func cleanupOutcome(out *mutationsvc.ScratchCleanupResponse, err error) (*selftestsvc.CleanupOutcome, error) {
	if out == nil {
		return nil, err
	}
	return &selftestsvc.CleanupOutcome{Phase: out.Phase, Publication: out.Publication, Response: out}, err
}
