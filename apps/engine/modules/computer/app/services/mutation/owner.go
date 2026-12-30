package mutation

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

type OwnerCommand struct {
	WorkspaceID string
	Operation   Operation
}

type OwnerResult struct {
	OperationID, WorkspaceID string
	ComputerGeneration       uint64
	Phase, Publication       string
	Scratch                  state.ScratchBinding
	Receipt                  *Receipt
	Failure                  *Failure
}

func (s *OwnerService) Execute(ctx context.Context, r OwnerCommand) (*OwnerResult, error) {
	if s == nil || s.engine == nil {
		return nil, invalid()
	}
	edit, err := folder.NewEdit(r.WorkspaceID, convert(r.Operation))
	if err != nil {
		return nil, err
	}
	binding, err := s.engine.bind(edit, s.selected.identity(), s.selected.ComputerGeneration, state.ConnectorOrigin{})
	if err != nil {
		return nil, err
	}
	out, err := s.engine.executeBound(ctx, binding, edit.Operation(), nil)
	if err != nil {
		return nil, err
	}
	return ownerResponse(s.selected, edit.Workspace(), out), nil
}

// OwnerSelection is supplied by the trusted composition, not selected by a
// renderer body. Generation binds the admitted attempt; it is never a new key.
// ProfileID isolates the durable owner operation from other application profiles.
type OwnerSelection struct {
	OperationID, OwnerID, ProfileID, ComputerID string
	ComputerGeneration                          uint64
}

type OwnerService struct {
	selected OwnerSelection
	engine   *Service
	// scratches is the engine's journal with the cleanups of a scratch folder.
	scratches        repo.ScratchRepository
	cleanupStarted   bool
	cleanupWorkspace string
	cleanupInventory *state.ScratchFileInventory
	cleanupResult    *ScratchCleanupResult
	cleanupError     error
}

func (s OwnerSelection) identity() state.Identity {
	return state.Identity{Scope: state.ScopeOwnerSettings, OperationID: s.OperationID,
		OwnerID: s.OwnerID, ProfileID: s.ProfileID, ComputerID: s.ComputerID}
}

func (s OwnerSelection) valid() bool {
	return state.Identifier(s.OperationID, 160) && state.Identifier(s.OwnerID, 80) &&
		state.Identifier(s.ProfileID, 160) && state.Identifier(s.ComputerID, 120) && s.ComputerGeneration <= state.MaxSafeInteger
}

// NewForOwnerExecution captures one current owner approval and a fixed ordinary
// lease. No Task/participant, durable admission or native effect is synthesized.
func NewForOwnerExecution(ctx context.Context, selected OwnerSelection, current capability.CurrentOwnerApproval, repository repo.ScratchRepository, native store.MutableWorkspace, digester client.MutationDigester, gate Gate, clock port.Clock) (*OwnerService, error) {
	if !selected.valid() || current == nil || repository == nil || native == nil || digester == nil || gate == nil || clock == nil {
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
	return &OwnerService{selected: selected, scratches: repository, engine: &Service{owner: owner, operationID: selected.OperationID,
		repository: repository, native: native, digester: digester, gate: gate, clock: clock, deadline: owner.deadline}}, nil
}

func ownerResponse(selected OwnerSelection, workspaceID string, out *attemptResult) *OwnerResult {
	return &OwnerResult{OperationID: selected.OperationID, WorkspaceID: workspaceID, ComputerGeneration: selected.ComputerGeneration,
		Phase: out.Phase, Publication: out.Publication, Receipt: out.Receipt, Failure: out.Failure}
}

// A retained result is metadata. Observation neither renews write authority nor
// dispatches a mutation. The root must select the same trusted owner/profile and
// the original persisted operation/generation, even after approval changes.
type OwnerObservation struct{ WorkspaceID, RelativePath string }

type ownerRecords interface {
	Load(context.Context, state.Identity) (*state.State, error)
}

type ownerObserver struct {
	selected OwnerSelection
	records  ownerRecords
	retained *Service
}

func NewOwnerObserver(selected OwnerSelection, records ownerRecords) (*ownerObserver, error) {
	if !selected.valid() || records == nil {
		return nil, invalid()
	}
	return &ownerObserver{selected: selected, records: records}, nil
}

func (s *ownerObserver) Observe(ctx context.Context, r OwnerObservation) (*OwnerResult, error) {
	if s == nil || s.records == nil || ctx == nil || ctx.Err() != nil || !state.Identifier(r.WorkspaceID, 120) || !state.RelativePath(r.RelativePath) {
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
		loaded, err := s.records.Load(ctx, s.selected.identity())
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
	return observeOwnerRecord(s.selected, r, record, publication)
}

// Observe retains a known memory-only terminal result in the current lifetime.
// A prepared peer is re-read without admitting, saving, tombstoning or executing.
func (s *OwnerService) Observe(ctx context.Context, r OwnerObservation) (*OwnerResult, error) {
	if s == nil || s.engine == nil {
		return nil, invalid()
	}
	observer := ownerObserver{selected: s.selected, records: s.engine.repository, retained: s.engine}
	return observer.Observe(ctx, r)
}

func observeOwnerRecord(selected OwnerSelection, r OwnerObservation, record *state.State, publication string) (*OwnerResult, error) {
	binding := record.Binding()
	if _, err := state.Restore(binding, record.Phase(), record.Receipt(), record.Failure()); err != nil {
		return nil, storeUnavailable()
	}
	if binding.Identity != selected.identity() || binding.ComputerGeneration != selected.ComputerGeneration || binding.WorkspaceID != r.WorkspaceID || binding.RelativePath != r.RelativePath {
		return nil, authority.Fail("COMPUTER_MUTATION_OPERATION_CONFLICT", "operation-store")
	}
	out := ownerResponse(selected, r.WorkspaceID, resultOf(record, publication))
	out.Scratch = binding.Scratch
	return out, nil
}
