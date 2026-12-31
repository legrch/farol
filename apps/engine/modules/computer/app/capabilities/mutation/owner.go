package mutation

import (
	"context"

	"github.com/legrch/farol/apps/engine/kernel/app/port/gate"
	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// ownerService is one attempt of a settings edit under the owner's approval.
type ownerService struct {
	selected state.SettingsSelection
	engine   *engine
}

var _ capability.SettingsExecution = (*ownerService)(nil)

// newOwnerExecution captures one current owner approval and a fixed ordinary
// lease. No Task/participant, durable admission or native effect is synthesized.
func newOwnerExecution(ctx context.Context, selected state.SettingsSelection, current capability.CurrentOwnerApproval, repository repo.MutationRepository, native store.MutableWorkspace, digester client.MutationDigester, lock gate.Gate, clock port.Clock) (*ownerService, error) {
	if !selected.Valid() || current == nil || repository == nil || native == nil || digester == nil || lock == nil || clock == nil {
		return nil, invalid()
	}
	now := clock.Now()
	owner := &ownerAuthority{selected: selected, source: current, clock: clock, deadline: now.Add(authority.OrdinaryExecutionLifetime)}
	if ctx != nil {
		if d, ok := ctx.Deadline(); ok && d.Before(owner.deadline) {
			owner.deadline = d
		}
	}
	if err := owner.live(ctx); err != nil {
		return nil, err
	}
	if err := owner.withCurrent(ctx, func(a authority.Approval) error {
		if err := owner.matches(a); err != nil {
			return err
		}
		owner.initial = a.Clone()
		if a.ExpiresAt.Before(owner.deadline) {
			owner.deadline = a.ExpiresAt
		}
		return owner.live(ctx)
	}); err != nil {
		return nil, err
	}
	if err := owner.live(ctx); err != nil {
		return nil, err
	}
	return &ownerService{selected: selected, engine: &engine{owner: owner,
		repository: repository, native: native, digester: digester, gate: lock, clock: clock, deadline: owner.deadline}}, nil
}

// Execute implements capability.SettingsExecution.
func (s *ownerService) Execute(ctx context.Context, workspace string, edit state.Edit) (*state.Outcome, error) {
	return settingsOutcome(s.execute(ctx, workspace, edit))
}

func (s *ownerService) execute(ctx context.Context, workspace string, op state.Operation) (*state.Outcome, error) {
	if s == nil || s.engine == nil {
		return nil, invalid()
	}
	edit, err := folder.NewEdit(workspace, op)
	if err != nil {
		return nil, err
	}
	binding, err := s.engine.bind(edit, s.selected.Identity(), s.selected.ComputerGeneration, state.ConnectorOrigin{})
	if err != nil {
		return nil, err
	}
	out, err := s.engine.executeBound(ctx, binding, edit.Operation())
	if err != nil {
		return nil, err
	}
	return out, nil
}

// Observer implements capability.SettingsExecution. The record keeps what it
// returns, which holds the engine and none of the edit's text.
func (s *ownerService) Observer() repo.SettingsObserver {
	if s == nil || s.engine == nil {
		return (*ownerObserver)(nil)
	}
	return &ownerObserver{selected: s.selected, records: s.engine.repository, retained: s.engine}
}

// A retained result is metadata. Observation neither renews write authority nor
// dispatches a mutation. The root must select the same trusted owner/profile and
// the original persisted operation/generation, even after approval changes. A
// known memory-only terminal result is retained in the current lifetime. A
// prepared peer is re-read without admitting, saving, tombstoning or executing.
type ownerObserver struct {
	selected state.SettingsSelection
	records  ownerRecords
	retained *engine
}

var _ repo.SettingsObserver = (*ownerObserver)(nil)

func newOwnerObserver(selected state.SettingsSelection, records ownerRecords) (*ownerObserver, error) {
	if !selected.Valid() || records == nil {
		return nil, invalid()
	}
	return &ownerObserver{selected: selected, records: records}, nil
}

// Observe implements repo.SettingsObserver.
func (s *ownerObserver) Observe(ctx context.Context, q repo.SettingsObservation) (*state.Outcome, error) {
	return settingsOutcome(s.observe(ctx, q))
}

func (s *ownerObserver) observe(ctx context.Context, q repo.SettingsObservation) (*state.Outcome, error) {
	if s == nil || s.records == nil || ctx == nil || ctx.Err() != nil || !state.Identifier(q.Workspace, 120) || !state.RelativePath(q.Path) {
		return nil, invalid()
	}
	record, publication, err := s.retained.lookup()
	if err != nil {
		return nil, err
	}
	if ctx.Err() != nil {
		return nil, authority.Fail("WORKSPACE_MUTATION_CANCELLED", "native-workspace")
	}
	if record == nil {
		loaded, err := s.records.Load(ctx, s.selected.Identity())
		if ctx.Err() != nil {
			return nil, authority.Fail("WORKSPACE_MUTATION_CANCELLED", "native-workspace")
		}
		if err != nil {
			return nil, storeUnavailable()
		}
		record, publication, err = s.retained.inspect(loaded)
		if err != nil {
			return nil, err
		}
	}
	if ctx.Err() != nil {
		return nil, authority.Fail("WORKSPACE_MUTATION_CANCELLED", "native-workspace")
	}
	if record == nil {
		return nil, authority.Fail("COMPUTER_MUTATION_OPERATION_NOT_FOUND", "operation-store")
	}
	return observeOwnerRecord(s.selected, q, record, publication)
}

func observeOwnerRecord(selected state.SettingsSelection, q repo.SettingsObservation, record *state.State, publication string) (*state.Outcome, error) {
	binding := record.Binding()
	if _, err := state.Restore(binding, record.Phase(), record.Receipt(), record.Failure()); err != nil {
		return nil, storeUnavailable()
	}
	if binding.Identity != selected.Identity() || binding.ComputerGeneration != selected.ComputerGeneration || binding.WorkspaceID != q.Workspace || binding.RelativePath != q.Path {
		return nil, authority.Fail("COMPUTER_MUTATION_OPERATION_CONFLICT", "operation-store")
	}
	return state.OutcomeOf(record, publication), nil
}

// settingsOutcome is the engine's result as the edits judge it. No result
// without an error is an unknown outcome.
func settingsOutcome(v *state.Outcome, err error) (*state.Outcome, error) {
	if err != nil || v == nil {
		return nil, authority.Fail(state.Disclosed(err))
	}
	return v, nil
}
