package selftest

import (
	"context"
	"sync"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	mutationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	selftestsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/selftest"
	mutationct "github.com/legrch/farol/apps/engine/modules/computer/contracts/mutation"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/contracts/workspace"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// Owner is the self-test's scratch effects over one ledger owner: the
// service that decides every step, the root's identity and approval, and the
// journal and native owners. The zero value refuses, as does one without a
// root's Authority.
type Owner struct {
	Service  *selftestsvc.Service
	Identity selftestsvc.Owner
	// Renew refreshes the current approval; Authority resolves the settings
	// authority of a publication.
	Renew      func(context.Context) error
	Authority  func(context.Context, domain.Publication) (capability.CurrentOwnerApproval, error)
	Repository repo.MutationRepository
	Native     store.MutableWorkspace
	Digester   client.MutationDigester
	// Clock is the root's; Fallback serves a root without one.
	Clock, Fallback port.Clock
}

func invalid() error {
	return &mutationct.Failure{Code: "COMPUTER_INVALID_REQUEST", Source: "contract", Retry: "never"}
}

func storeUnavailable() error { return workspacect.StoreUnavailable() }

func (o Owner) rooted() bool { return o.Service != nil && o.Authority != nil }

func (o Owner) selection(operation string, generation uint64) mutationsvc.OwnerSelection {
	return mutationsvc.OwnerSelection{OperationID: operation, OwnerID: o.Identity.OwnerID, ProfileID: o.Identity.ProfileID, ComputerID: o.Identity.ComputerID, ComputerGeneration: generation}
}

// engines refreshes the current approval and resolves the settings authority
// of publication, then returns the factory of the ordinary owner engine of
// operation under that authority.
func (o Owner) engines(ctx context.Context, operation string, publication domain.Publication) (func(context.Context, uint64, store.MutableWorkspace) (*mutationsvc.OwnerService, error), error) {
	if err := o.Renew(ctx); err != nil {
		return nil, err
	}
	current, err := o.Authority(ctx, publication)
	if err != nil {
		return nil, err
	}
	clock := o.Clock
	if clock == nil {
		clock = o.Fallback
	}
	return func(ctx context.Context, generation uint64, native store.MutableWorkspace) (*mutationsvc.OwnerService, error) {
		return mutationsvc.NewForOwnerExecution(ctx, o.selection(operation, generation), current, o.Repository, native, o.Digester, &sync.Mutex{}, clock)
	}, nil
}

// CreateScratch accepts only an existing approved workspace and an
// owner-selected operation ID, never a path, and wires the service's scratch
// creation to the staged native workspace and the ordinary owner engine
// under the current approval.
func (o Owner) CreateScratch(ctx context.Context, run *selftestsvc.Run, operation, workspace string, publication domain.Publication) (*mutationsvc.OwnerResult, error) {
	if !o.rooted() {
		return nil, invalid()
	}
	native, _ := o.Native.(selftestsvc.StagedNative)
	out, err := o.Service.CreateScratch(ctx, selftestsvc.CreateScratchCommand{Run: run, OperationID: operation, Workspace: workspace, Generation: publication.Generation,
		Native: native, Invalid: invalid, Unavailable: storeUnavailable,
		Authorize: func(ctx context.Context) (selftestsvc.ScratchEngines, error) {
			engines, err := o.engines(ctx, operation, publication)
			if err != nil {
				return nil, err
			}
			return func(ctx context.Context, generation uint64, native store.MutableWorkspace) (*selftestsvc.ScratchEngine, error) {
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

// ObserveScratch reads the original owner identity only. It does not
// allocate a new lease, alter the historical record or dispatch another
// effect.
func (o Owner) ObserveScratch(ctx context.Context, operation, workspace string, generation uint64) (*mutationsvc.OwnerResult, error) {
	if !o.rooted() {
		return nil, invalid()
	}
	out, err := o.Service.ObserveScratch(ctx, selftestsvc.ObserveScratchQuery{OperationID: operation, Workspace: workspace, Generation: generation,
		Invalid: invalid, Unavailable: storeUnavailable,
		Observer: func(ctx context.Context, workspace, path string) (*selftestsvc.ScratchOutcome, error) {
			observer, err := mutationsvc.NewOwnerObserver(o.selection(operation, generation), o.Repository)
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
func scratchOutcome(out *mutationsvc.OwnerResult, err error) (*selftestsvc.ScratchOutcome, error) {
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
func ownerResponse(out *selftestsvc.ScratchOutcome) *mutationsvc.OwnerResult {
	if out == nil {
		return nil
	}
	response, _ := out.Response.(*mutationsvc.OwnerResult)
	return response
}
