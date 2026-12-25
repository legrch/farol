package selftest

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	mutationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	selftestsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/selftest"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// CleanupScratch wires the service's cleanup of run to the native removals,
// the repository and the ordinary owner engine under the current approval.
func (o Owner) CleanupScratch(ctx context.Context, run *selftestsvc.Run, publication domain.Publication) (*mutationsvc.ScratchCleanupResult, error) {
	if !o.rooted() {
		return nil, storeUnavailable()
	}
	native, _ := o.Native.(store.ScratchCleanupWorkspace)
	fileNative, _ := o.Native.(store.ScratchFileCleanupWorkspace)
	out, err := o.Service.CleanupScratch(ctx, selftestsvc.CleanupScratchCommand{Run: run, Generation: publication.Generation,
		Owner: o.Identity, Native: native, FileNative: fileNative, Load: func(ctx context.Context, id state.Identity) (*state.State, error) {
			return o.Repository.Load(ctx, id)
		}, Invalid: invalid, Unavailable: storeUnavailable,
		Engine: func(ctx context.Context, generation uint64) (*selftestsvc.CleanupEngine, error) {
			engines, err := o.engines(ctx, run.Operation(), publication)
			if err != nil {
				return nil, err
			}
			service, err := engines(ctx, generation, o.Native)
			if err != nil {
				return nil, err
			}
			return &selftestsvc.CleanupEngine{
				Scratch: func(ctx context.Context, workspace string, worker store.ScratchCleanupWorkspace) (*selftestsvc.CleanupOutcome, error) {
					return cleanupOutcome(service.CleanupScratch(ctx, workspace, worker))
				},
				File: func(ctx context.Context, workspace string, inventory state.ScratchFileInventory, directory store.ScratchDirectoryCustody, file store.ScratchFileCustody, worker store.ScratchFileCleanupWorkspace) (*selftestsvc.CleanupOutcome, error) {
					return cleanupOutcome(service.CleanupScratchFile(ctx, workspace, inventory, directory, file, worker))
				}}, nil
		}})
	if out == nil || out.Response == nil {
		return nil, err
	}
	response, _ := out.Response.Response.(*mutationsvc.ScratchCleanupResult)
	return response, err
}

// cleanupOutcome is the engine's cleanup response as the service reads it.
func cleanupOutcome(out *mutationsvc.ScratchCleanupResult, err error) (*selftestsvc.CleanupOutcome, error) {
	if out == nil {
		return nil, err
	}
	return &selftestsvc.CleanupOutcome{Phase: out.Phase, Publication: out.Publication, Response: out}, err
}
