package selftest

import (
	"context"
	"errors"
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// OpenExecutionCommand selects a version four self-test of OperationID in
// Workspace on one already qualified connector slot. Ready reports the slot
// the caller's own current slot under the requested publication; Generation
// is that publication's decimal computer generation. Confirm checks the slot
// is still the live connector, Authority the requested publication's
// settings authority. Valid is the operation ID syntax; Invalid and
// Unavailable are the boundary's refusals.
type OpenExecutionCommand struct {
	OperationID, Workspace, Generation string
	Ready                              bool
	Owner                              Owner
	Valid                              func(string) bool
	Confirm, Authority                 func(context.Context) error
	Repository                         repo.SelfTestRepository
	Steps                              Steps
	Origin                             any
	Invalid, Unavailable               func() error
}

// OpenExecutionResult is the new durable parent.
type OpenExecutionResult struct{ Execution *Execution }

// OpenExecution builds the durable parent of one connector selection. It
// performs no journal write, approval renewal or native effect: it checks
// the slot and authority once, binds the version four plan to the root's
// owner, and composes the parent's preflight as the same slot check then
// the same authority check. The caller retains the parent for its lifetime.
func (v *Service) OpenExecution(ctx context.Context, cmd OpenExecutionCommand) (*OpenExecutionResult, error) {
	if cmd.Valid == nil || cmd.Confirm == nil || cmd.Authority == nil || cmd.Invalid == nil || cmd.Unavailable == nil {
		return nil, ErrUnavailable
	}
	ids, valid := DeriveIDs(cmd.OperationID, 4, cmd.Valid)
	if !cmd.Ready || !valid || !mutation.Identifier(cmd.Workspace, 120) {
		return nil, cmd.Unavailable()
	}
	if err := cmd.Confirm(ctx); err != nil {
		return nil, err
	}
	generation, err := strconv.ParseUint(cmd.Generation, 10, 64)
	if err != nil || generation > mutation.MaxSafeInteger || strconv.FormatUint(generation, 10) != cmd.Generation {
		return nil, cmd.Invalid()
	}
	if err := cmd.Authority(ctx); err != nil {
		return nil, err
	}
	if cmd.Repository == nil {
		return nil, cmd.Unavailable()
	}
	binding := mutation.SelfTestBinding{Identity: cmd.Owner.identity(mutation.ScopeOwnerSettings, cmd.OperationID), WorkspaceID: cmd.Workspace, ComputerGeneration: generation, Version: 4}
	if !binding.Valid() {
		return nil, cmd.Invalid()
	}
	owner, err := v.NewPlanOwner(ctx, NewPlanOwnerCommand{IDs: ids, Workspace: cmd.Workspace, Steps: cmd.Steps})
	if err != nil {
		return nil, cmd.Unavailable()
	}
	confirm, authority := cmd.Confirm, cmd.Authority
	preflight := func(ctx context.Context) error {
		if err := confirm(ctx); err != nil {
			return err
		}
		return authority(ctx)
	}
	out, err := v.NewExecution(ctx, NewExecutionCommand{Binding: binding, Repository: cmd.Repository, Preflight: preflight, Owner: owner.Owner, Version: 4, Origin: cmd.Origin})
	if err != nil {
		return nil, cmd.Unavailable()
	}
	return &OpenExecutionResult{Execution: out.Execution}, nil
}

// SelectConnectorCommand selects the original durable parent of one
// connector selection.
type SelectConnectorCommand struct{ Open OpenExecutionCommand }

// SelectConnectorResult is the operation's retained durable parent.
type SelectConnectorResult struct{ Execution *Execution }

// SelectConnector opens the selection's durable parent and retains the
// original one across duplicate calls. A refused opening keeps its error;
// another binding for a retained operation is Open's Invalid refusal, and
// any other registry refusal its Unavailable one. It never turns a lost
// admission into a new execution.
func (v *Service) SelectConnector(ctx context.Context, cmd SelectConnectorCommand) (*SelectConnectorResult, error) {
	opened, err := v.OpenExecution(ctx, cmd.Open)
	if err != nil {
		return nil, err
	}
	out, err := v.SelectExecution(ctx, SelectExecutionCommand{Execution: opened.Execution})
	if errors.Is(err, ErrConflict) {
		return nil, cmd.Open.Invalid()
	}
	if err != nil {
		return nil, cmd.Open.Unavailable()
	}
	return &SelectConnectorResult{Execution: out.Execution}, nil
}
