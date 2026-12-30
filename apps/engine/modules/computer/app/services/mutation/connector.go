package mutation

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

type ConnectorCommand struct {
	WorkspaceID string
	Operation   Operation
}

type ConnectorResult struct {
	OperationID, WorkspaceID, RelativePath string
	ComputerGeneration                     uint64
	Origin                                 state.ConnectorOrigin
	Phase, Publication                     string
	Receipt                                *Receipt
	Failure                                *Failure
}

func (s *ConnectorService) Execute(ctx context.Context, r ConnectorCommand) (*ConnectorResult, error) {
	if s == nil || s.engine == nil {
		return nil, invalid()
	}
	edit, err := folder.NewEdit(r.WorkspaceID, convert(r.Operation))
	if err != nil {
		return nil, err
	}
	return s.execute(ctx, edit)
}

// Select names the workspace and operation of this command.
func (c *ConnectorCommand) Select(workspaceID string, operation Operation) {
	c.WorkspaceID, c.Operation = workspaceID, operation
}

// ConnectorOwner is selected by the authenticated profile composition. Stable
// operation identity survives a connector lifetime; it confers no authority.
type ConnectorOwner struct {
	OperationID, OwnerID, ProfileID, ComputerID string
}

type ConnectorSelection struct {
	ConnectorOwner
	ComputerGeneration uint64
	Origin             state.ConnectorOrigin
}

type ConnectorService struct {
	selected ConnectorSelection
	engine   *Service
}

func (s ConnectorOwner) identity() state.Identity {
	return state.Identity{Scope: state.ScopeConnector, OperationID: s.OperationID,
		OwnerID: s.OwnerID, ProfileID: s.ProfileID, ComputerID: s.ComputerID}
}

func (s ConnectorOwner) valid() bool {
	return state.Identifier(s.OperationID, 160) && state.Identifier(s.OwnerID, 80) &&
		state.Identifier(s.ProfileID, 160) && state.Identifier(s.ComputerID, 120)
}

// NewForConnectorExecution uses the existing selected lease and mutation engine.
// It neither mints a lease nor constructs a repository or a second operation key.
// Original host/call fields must come from trusted composition, never the body.
func NewForConnectorExecution(selected ConnectorSelection, lease execution, repository repo.MutationRepository, native store.MutableWorkspace, digester client.MutationDigester, gate Gate, clock port.Clock) (*ConnectorService, error) {
	if !selected.valid() || selected.ComputerGeneration > state.MaxSafeInteger || !selected.Origin.Valid() || lease == nil {
		return nil, invalid()
	}
	b, o := lease.Binding(), selected.Origin
	if b.OwnerID != selected.OwnerID || b.SessionID != o.SessionID || b.TaskID != o.TaskID || b.TaskEpoch != o.TaskEpoch || b.ParticipantID != o.ParticipantID || b.TurnID != o.TurnID {
		return nil, authority.Fail("AUTHORITY_TASK_MISMATCH", "task-grant")
	}
	bound := &connectorMutationLease{execution: lease, selected: selected}
	engine, err := New(selected.OperationID, bound, repository, native, digester, gate, clock)
	if err != nil {
		return nil, err
	}
	return &ConnectorService{selected: selected, engine: engine}, nil
}

// Bind the stored Computer identity to each snapshot used by the original
// engine, including the last check before native publication and disclosure.
type connectorMutationLease struct {
	execution
	selected ConnectorSelection
}

func (l *connectorMutationLease) WithSnapshot(ctx context.Context, participant string, inspect func(port.AccessSnapshot) error) error {
	calls := 0
	var inspected error
	err := l.execution.WithSnapshot(ctx, participant, func(snapshot port.AccessSnapshot) error {
		calls++
		if calls != 1 {
			inspected = authority.Fail("COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store")
			return inspected
		}
		p, a := snapshot.Participant, snapshot.Approval
		if p == nil || a == nil || p.Grant.ComputerID != l.selected.ComputerID || p.Grant.ComputerGeneration != l.selected.ComputerGeneration || a.ComputerID != l.selected.ComputerID || a.Generation != l.selected.ComputerGeneration {
			inspected = authority.Fail("AUTHORITY_COMPUTER_MISMATCH", "computer-policy")
		} else {
			inspected = inspect(snapshot)
		}
		return inspected
	})
	if err != nil {
		return err
	}
	if calls != 1 {
		return authority.Fail("COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store")
	}
	return inspected
}

func (s *ConnectorService) execute(ctx context.Context, edit folder.Edit) (*ConnectorResult, error) {
	if edit.Kind() != s.selected.Origin.Operation {
		return nil, invalid()
	}
	binding, err := s.engine.bind(edit, s.selected.identity(), s.selected.ComputerGeneration, s.selected.Origin)
	if err != nil {
		return nil, err
	}
	out, err := s.engine.executeBound(ctx, binding, edit.Operation(), nil)
	if err != nil {
		return nil, err
	}
	return connectorResponse(binding, out), nil
}

// refusedAsHeld reports that the engine's one attempt ran nothing because the
// journal already held the operation under another binding.
func (s *ConnectorService) refusedAsHeld() bool {
	if s == nil || s.engine == nil {
		return false
	}
	s.engine.gate.Lock()
	defer s.engine.gate.Unlock()
	return s.engine.refusedAsHeld
}

func connectorResponse(binding state.Binding, out *attemptResult) *ConnectorResult {
	return &ConnectorResult{OperationID: binding.Identity.OperationID, WorkspaceID: binding.WorkspaceID,
		RelativePath: binding.RelativePath, ComputerGeneration: binding.ComputerGeneration, Origin: binding.Connector,
		Phase: out.Phase, Publication: out.Publication, Receipt: out.Receipt, Failure: out.Failure}
}
