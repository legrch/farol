package selftest

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/selftest"
)

// Scratch is the self-test's scratch effects over one ledger owner: the
// service that decides every step, the root's identity, the owner of the
// mutations under the root's approval, and the journal and native owners. The
// zero value refuses, as does one without a root's Engines.
type Scratch struct {
	Service    *Service
	Identity   Owner
	Engines    capability.SelfTestScratches
	Repository repo.MutationJournal
	Native     store.ScratchWorkspace
}

func (o Scratch) rooted() bool { return o.Service != nil && o.Engines != nil }

// CreateScratch accepts only an existing approved workspace and an
// owner-selected operation ID, never a path, and wires the service's scratch
// creation to the staged native workspace and the ordinary owner engine
// under the current approval.
func (c Connector) CreateScratch(ctx context.Context, run *Run, operation, workspace string, publication connector.Publication) (*selftest.Scratch, error) {
	o := c.scratch()
	if !o.rooted() {
		return nil, c.invalid()
	}
	return o.Service.createScratch(ctx, scratchCreation{run: run, operation: operation, workspace: workspace, generation: publication.Generation,
		native: o.Native, invalid: c.invalid, unavailable: c.unavailable,
		authorize: func(ctx context.Context) (capability.SelfTestEngines, error) {
			return o.Engines.Authorize(ctx, operation, publication)
		}})
}

// ObserveScratch reads the original owner identity only. It does not
// allocate a new lease, alter the historical record or dispatch another
// effect.
func (c Connector) ObserveScratch(ctx context.Context, operation, workspace string, generation uint64) (*selftest.Scratch, error) {
	o := c.scratch()
	if !o.rooted() {
		return nil, c.invalid()
	}
	return o.Service.observeScratch(ctx, scratchObservation{operation: operation, workspace: workspace, generation: generation,
		invalid: c.invalid, unavailable: c.unavailable,
		observer: func(ctx context.Context, workspace, path string) (*selftest.Scratch, error) {
			return o.Engines.Observe(ctx, operation, generation, workspace, path)
		}})
}

// CleanupScratch wires the service's cleanup of run to the native removals,
// the repository and the ordinary owner engine under the current approval.
func (c Connector) CleanupScratch(ctx context.Context, run *Run, publication connector.Publication) (*selftest.Removal, error) {
	o := c.scratch()
	if !o.rooted() {
		return nil, c.unavailable()
	}
	return o.Service.cleanupScratch(ctx, scratchCleanup{run: run, generation: publication.Generation,
		owner: o.Identity, native: o.Native, fileNative: o.Native, load: func(ctx context.Context, id mutation.Identity) (*mutation.State, error) {
			return o.Repository.Load(ctx, id)
		}, invalid: c.invalid, unavailable: c.unavailable,
		engine: func(ctx context.Context, generation uint64) (capability.SelfTestEngine, error) {
			engines, err := o.Engines.Authorize(ctx, run.Operation(), publication)
			if err != nil {
				return nil, err
			}
			return engines(ctx, generation, o.Native)
		}})
}

// MutateFixture wires the service's fixture file mutation to the
// scratch-bound native workspace, the repository and the connector's
// mutation of operation under call.
func (c Connector) MutateFixture(ctx context.Context, run *Run, operation, call string, edit bool) (*selftest.Outcome, error) {
	o := c.scratch()
	if !o.rooted() || !c.present() {
		return nil, c.invalid()
	}
	return o.Service.mutateFile(ctx, fileMutation{run: run, operation: operation, call: call, edit: edit, valid: c.Valid, native: o.Native,
		owner: o.Identity,
		load: func(ctx context.Context, id mutation.Identity) (*mutation.State, error) {
			return o.Repository.Load(ctx, id)
		},
		invalid: c.invalid, unavailable: c.unavailable, mutate: c.Files.Mutate})
}
