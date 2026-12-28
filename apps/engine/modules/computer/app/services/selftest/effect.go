package selftest

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// Scratch is the self-test's scratch effects over one ledger owner: the
// service that decides every step, the root's identity, the owner of the
// mutations under the root's approval, and the journal and native owners. The
// zero value refuses, as does one without a root's Engines.
type Scratch struct {
	Service    *Service
	Identity   Owner
	Engines    capability.SelfTestScratches
	Repository repo.MutationRepository
	Native     store.MutableWorkspace
}

func (o Scratch) rooted() bool { return o.Service != nil && o.Engines != nil }

// CreateScratch accepts only an existing approved workspace and an
// owner-selected operation ID, never a path, and wires the service's scratch
// creation to the staged native workspace and the ordinary owner engine
// under the current approval.
func (c Connector) CreateScratch(ctx context.Context, run *Run, operation, workspace string, publication connector.Publication) (*client.SelfTestScratch, error) {
	o := c.scratch()
	if !o.rooted() {
		return nil, c.invalid()
	}
	native, _ := o.Native.(StagedNative)
	out, err := o.Service.CreateScratch(ctx, CreateScratchCommand{Run: run, OperationID: operation, Workspace: workspace, Generation: publication.Generation,
		Native: native, Invalid: c.invalid, Unavailable: c.unavailable,
		Authorize: func(ctx context.Context) (capability.SelfTestEngines, error) {
			return o.Engines.Authorize(ctx, operation, publication)
		}})
	if out == nil {
		return nil, err
	}
	return out.Outcome, err
}

// ObserveScratch reads the original owner identity only. It does not
// allocate a new lease, alter the historical record or dispatch another
// effect.
func (c Connector) ObserveScratch(ctx context.Context, operation, workspace string, generation uint64) (*client.SelfTestScratch, error) {
	o := c.scratch()
	if !o.rooted() {
		return nil, c.invalid()
	}
	out, err := o.Service.ObserveScratch(ctx, ObserveScratchQuery{OperationID: operation, Workspace: workspace, Generation: generation,
		Invalid: c.invalid, Unavailable: c.unavailable,
		Observer: func(ctx context.Context, workspace, path string) (*client.SelfTestScratch, error) {
			return o.Engines.Observe(ctx, operation, generation, workspace, path)
		}})
	if err != nil {
		return nil, err
	}
	return out.Outcome, nil
}

// CleanupScratch wires the service's cleanup of run to the native removals,
// the repository and the ordinary owner engine under the current approval.
func (c Connector) CleanupScratch(ctx context.Context, run *Run, publication connector.Publication) (*client.SelfTestRemoval, error) {
	o := c.scratch()
	if !o.rooted() {
		return nil, c.unavailable()
	}
	native, _ := o.Native.(store.ScratchCleanupWorkspace)
	fileNative, _ := o.Native.(store.ScratchFileCleanupWorkspace)
	out, err := o.Service.CleanupScratch(ctx, CleanupScratchCommand{Run: run, Generation: publication.Generation,
		Owner: o.Identity, Native: native, FileNative: fileNative, Load: func(ctx context.Context, id mutation.Identity) (*mutation.State, error) {
			return o.Repository.Load(ctx, id)
		}, Invalid: c.invalid, Unavailable: c.unavailable,
		Engine: func(ctx context.Context, generation uint64) (capability.SelfTestEngine, error) {
			engines, err := o.Engines.Authorize(ctx, run.Operation(), publication)
			if err != nil {
				return nil, err
			}
			return engines(ctx, generation, o.Native)
		}})
	if out == nil {
		return nil, err
	}
	return out.Response, err
}

// MutateFixture wires the service's fixture file mutation to the
// scratch-bound native workspace, the repository and the connector's
// mutation of operation under call.
func (c Connector) MutateFixture(ctx context.Context, run *Run, operation, call string, edit bool) (*client.SelfTestOutcome, error) {
	o := c.scratch()
	if !o.rooted() || !c.present() {
		return nil, c.invalid()
	}
	native, _ := o.Native.(store.ScratchBoundMutableWorkspace)
	out, err := o.Service.MutateFile(ctx, MutateFileCommand{Run: run, OperationID: operation, CallID: call, Edit: edit, Valid: c.Valid, Native: native,
		Owner: o.Identity,
		Load: func(ctx context.Context, id mutation.Identity) (*mutation.State, error) {
			return o.Repository.Load(ctx, id)
		},
		Invalid: c.invalid, Unavailable: c.unavailable, Mutate: c.Files.Mutate})
	if out == nil {
		return nil, err
	}
	return out.Outcome, err
}
