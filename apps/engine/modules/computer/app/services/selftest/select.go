package selftest

import (
	"context"
	"errors"
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	testplan "github.com/legrch/farol/apps/engine/modules/computer/domain/plan"
)

// connectorOpening selects a version four self-test of operation in workspace
// on one already qualified connector slot. ready reports the slot the
// caller's own current slot under the requested publication; generation is
// that publication's decimal computer generation. confirm checks the slot is
// still the live connector, authority the requested publication's settings
// authority. valid is the operation ID syntax; invalid and unavailable are
// the boundary's refusals.
type connectorOpening struct {
	operation, workspace, generation string
	ready                            bool
	owner                            Owner
	valid                            func(string) bool
	confirm, authority               func(context.Context) error
	repository                       repo.SelfTestRepository
	steps                            Steps
	origin                           any
	invalid, unavailable             func() error
}

// openExecution builds the durable parent of one connector selection. It
// performs no journal write, approval renewal or native effect: it checks
// the slot and authority once, binds the version four plan to the root's
// owner, and composes the parent's preflight as the same slot check then
// the same authority check. The caller retains the parent for its lifetime.
func (v *Service) openExecution(ctx context.Context, cmd connectorOpening) (*Execution, error) {
	if cmd.valid == nil || cmd.confirm == nil || cmd.authority == nil || cmd.invalid == nil || cmd.unavailable == nil {
		return nil, ErrUnavailable
	}
	ids, valid := testplan.DeriveIDs(cmd.operation, 4, cmd.valid)
	if !cmd.ready || !valid || !mutation.Identifier(cmd.workspace, 120) {
		return nil, cmd.unavailable()
	}
	if err := cmd.confirm(ctx); err != nil {
		return nil, err
	}
	generation, err := strconv.ParseUint(cmd.generation, 10, 64)
	if err != nil || generation > mutation.MaxSafeInteger || strconv.FormatUint(generation, 10) != cmd.generation {
		return nil, cmd.invalid()
	}
	if err := cmd.authority(ctx); err != nil {
		return nil, err
	}
	if cmd.repository == nil {
		return nil, cmd.unavailable()
	}
	binding := mutation.SelfTestBinding{Identity: cmd.owner.identity(mutation.ScopeOwnerSettings, cmd.operation), WorkspaceID: cmd.workspace, ComputerGeneration: generation, Version: 4}
	if !binding.Valid() {
		return nil, cmd.invalid()
	}
	owner, err := v.newPlanOwner(ids, cmd.workspace, cmd.steps)
	if err != nil {
		return nil, cmd.unavailable()
	}
	confirm, authority := cmd.confirm, cmd.authority
	preflight := func(ctx context.Context) error {
		if err := confirm(ctx); err != nil {
			return err
		}
		return authority(ctx)
	}
	out, err := v.newExecution(durableParent{binding: binding, repository: cmd.repository, preflight: preflight, owner: owner, version: 4, origin: cmd.origin})
	if err != nil {
		return nil, cmd.unavailable()
	}
	return out, nil
}

// selectConnector opens the selection's durable parent and retains the
// original one across duplicate calls. A refused opening keeps its error;
// another binding for a retained operation is the opening's invalid refusal,
// and any other registry refusal its unavailable one. It never turns a lost
// admission into a new execution.
func (v *Service) selectConnector(ctx context.Context, cmd connectorOpening) (*Execution, error) {
	opened, err := v.openExecution(ctx, cmd)
	if err != nil {
		return nil, err
	}
	out, err := Select(v, opened)
	if errors.Is(err, errConflict) {
		return nil, cmd.invalid()
	}
	if err != nil {
		return nil, cmd.unavailable()
	}
	return out, nil
}
