package mutation

import (
	"context"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	"github.com/legrch/farol/apps/engine/kernel/app/pkg/gate"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// ownerService is one attempt of a settings edit under the owner's approval.
type ownerService struct {
	selected mutation.SettingsSelection
	engine   *engine
}

var _ capabilityport.SettingsExecution = (*ownerService)(nil)

// newOwnerExecution captures one current owner approval and a fixed ordinary
// lease. No Task/participant, durable admission or native effect is synthesized.
func newOwnerExecution(ctx context.Context, selected mutation.SettingsSelection, current capabilityport.CurrentOwnerApproval, repository repoport.MutationRepository, native clientport.MutableWorkspace, digester clientport.MutationDigester, lock gate.Gate, watch clock.Clock) (*ownerService, error) {
	if !selected.Valid() || current == nil || repository == nil || native == nil || digester == nil || lock == nil || watch == nil {
		return nil, invalid()
	}
	now := watch.Now()
	owner := &ownerAuthority{
		selected: selected,
		source:   current,
		clock:    watch,
		deadline: now.Add(authority.OrdinaryExecutionLifetime),
	}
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
	return &ownerService{
		selected: selected,
		engine: &engine{
			owner:      owner,
			repository: repository,
			native:     native,
			digester:   digester,
			gate:       lock,
			clock:      watch,
			deadline:   owner.deadline,
		},
	}, nil
}

// Execute implements capability.SettingsExecution.
func (s *ownerService) Execute(ctx context.Context, params capabilityport.SettingsExecutionExecuteParams) (*mutation.Outcome, error) {
	return settingsOutcome(s.execute(ctx, params.Workspace, params.Edit))
}

func (s *ownerService) execute(ctx context.Context, workspace string, op mutation.Operation) (*mutation.Outcome, error) {
	if s == nil || s.engine == nil {
		return nil, invalid()
	}
	edit, err := folder.NewEdit(workspace, op)
	if err != nil {
		return nil, err
	}
	binding, err := s.engine.bind(edit, s.selected.Identity(), s.selected.ComputerGeneration, mutation.ConnectorOrigin{})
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
func (s *ownerService) Observer() repoport.SettingsObserver {
	if s == nil || s.engine == nil {
		return (*ownerObserver)(nil)
	}
	return &ownerObserver{
		selected: s.selected,
		records:  s.engine.repository,
		retained: s.engine,
	}
}

// A retained result is metadata. Observation neither renews write authority nor
// dispatches a mutation. The root must select the same trusted owner/profile and
// the original persisted operation/generation, even after approval changes. A
// known memory-only terminal result is retained in the current lifetime. A
// prepared peer is re-read without admitting, saving, tombstoning or executing.
type ownerObserver struct {
	selected mutation.SettingsSelection
	records  ownerRecords
	retained *engine
}

var _ repoport.SettingsObserver = (*ownerObserver)(nil)

func newOwnerObserver(selected mutation.SettingsSelection, records ownerRecords) (*ownerObserver, error) {
	if !selected.Valid() || records == nil {
		return nil, invalid()
	}
	return &ownerObserver{
		selected: selected,
		records:  records,
	}, nil
}

// ObserveEdit implements repo.SettingsObserver.
func (s *ownerObserver) ObserveEdit(ctx context.Context, q repoport.SettingsObservation) (*mutation.Outcome, error) {
	return settingsOutcome(s.observe(ctx, q))
}

func (s *ownerObserver) observe(ctx context.Context, q repoport.SettingsObservation) (*mutation.Outcome, error) {
	if s == nil || s.records == nil || ctx == nil || ctx.Err() != nil || !mutation.Identifier(q.Workspace, 120) || !mutation.RelativePath(q.Path) {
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
		loaded, err := s.records.LoadMutation(ctx, s.selected.Identity())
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

func observeOwnerRecord(selected mutation.SettingsSelection, q repoport.SettingsObservation, record *mutation.State, publication string) (*mutation.Outcome, error) {
	binding := record.Binding()
	if _, err := mutation.Rehydrate(binding, record.Phase(), record.Receipt(), record.Failure()); err != nil {
		return nil, storeUnavailable()
	}
	if binding.Identity != selected.Identity() || binding.ComputerGeneration != selected.ComputerGeneration || binding.WorkspaceID != q.Workspace || binding.RelativePath != q.Path {
		return nil, authority.Fail("COMPUTER_MUTATION_OPERATION_CONFLICT", "operation-store")
	}
	return mutation.OutcomeOf(record, publication), nil
}

// settingsOutcome is the engine's result as the edits judge it. No result
// without an error is an unknown outcome.
func settingsOutcome(v *mutation.Outcome, err error) (*mutation.Outcome, error) {
	if err != nil || v == nil {
		return nil, authority.Fail(mutation.Disclosed(err))
	}
	return v, nil
}
