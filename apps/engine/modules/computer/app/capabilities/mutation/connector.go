package mutation

import (
	"context"
	"errors"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// connectorService is one attempt of a connector's edit.
type connectorService struct {
	selected mutation.Selection
	engine   *engine
}

// Bind the stored Computer identity to each snapshot used by the original
// engine, including the last check before native publication and disclosure.
type connectorMutationLease struct {
	capabilityport.Execution
	selected mutation.Selection
}

func (l *connectorMutationLease) WithSnapshot(ctx context.Context, params repoport.WithSnapshotParams) error {
	participant := params.ParticipantID
	inspect := params.Inspect

	calls := 0
	var inspected error
	err := l.Execution.WithSnapshot(ctx, repoport.WithSnapshotParams{
		ParticipantID: participant,
		Inspect: func(snapshot authority.Snapshot) error {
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
		},
	})
	if err != nil {
		return err
	}
	if calls != 1 {
		return authority.Fail("COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store")
	}
	return inspected
}

// Check qualifies the pinned target under the original lease. The engine
// checks it again at admission, native publication and disclosure.
func (s *connectorService) Check(ctx context.Context, edit folder.Edit) error {
	_, err := s.engine.current(ctx, edit.Workspace(), edit.Path(), nil, nil)
	return err
}

func (s *connectorService) Execute(ctx context.Context, edit folder.Edit) (*mutation.ConnectorOutcome, error) {
	if s == nil || s.engine == nil {
		return nil, invalid()
	}
	if edit.Kind() != s.selected.Origin.Operation {
		return nil, invalid()
	}
	binding, err := s.engine.bind(edit, s.selected.Identity(), s.selected.ComputerGeneration, s.selected.Origin)
	if err != nil {
		return nil, err
	}
	out, err := s.engine.executeBound(ctx, binding, edit.Operation())
	if err != nil {
		return nil, err
	}
	return connectorResponse(binding, out), nil
}

// RefusedAsHeld reports that the engine's one attempt ran nothing because the
// journal already held the operation under another binding.
func (s *connectorService) RefusedAsHeld() bool {
	if s == nil || s.engine == nil {
		return false
	}
	s.engine.gate.Lock()
	defer s.engine.gate.Unlock()
	return s.engine.refusedAsHeld
}

// Observer allows the trusted root to supply a current read-only connector
// guard after reconnect. The original write lease is never replaced or renewed.
func (s *connectorService) Observer(current capabilityport.CurrentMutationObservation) (capabilityport.MutationObserver, error) {
	if s == nil || s.engine == nil {
		return nil, invalid()
	}
	reader, err := newConnectorObserver(s.selected.Owner, s.engine.repository, current)
	if err != nil {
		return nil, err
	}
	reader.retained = s.engine
	return reader, nil
}

func connectorResponse(binding mutation.Binding, out *mutation.Outcome) *mutation.ConnectorOutcome {
	return &mutation.ConnectorOutcome{
		Outcome:      *out,
		RelativePath: binding.RelativePath,
		Origin:       binding.Connector,
	}
}

// connectorObserver reads retained metadata under current read authority. It
// has no executor, payload, Admit, Save or native mutation path. The response
// retains the journal's ORIGINAL origin, even under a later connector lifetime.
type connectorObserver struct {
	owner    mutation.Owner
	records  ownerRecords
	current  capabilityport.CurrentMutationObservation
	retained *engine
}

// newConnectorObserver is for a cold owner without a retained attempt. Root must
// use the original attempt's Observer when that attempt exists: a disk reload
// must never upgrade its lost acknowledgement or memory-only publication.
func newConnectorObserver(owner mutation.Owner, records ownerRecords, current capabilityport.CurrentMutationObservation) (*connectorObserver, error) {
	if !owner.Valid() || records == nil || current == nil {
		return nil, invalid()
	}
	return &connectorObserver{
		owner:   owner,
		records: records,
		current: current,
	}, nil
}

func (s *connectorObserver) authorized(ctx context.Context, workspaceID, relativePath string, inspect func() error) error {
	if ctx == nil || ctx.Err() != nil {
		return authority.Fail("WORKSPACE_MUTATION_CANCELLED", "native-workspace")
	}
	calls := 0
	var inspected error
	err := s.current.WithMutationObservation(ctx, capabilityport.WithMutationObservationParams{
		Identity:     s.owner.Identity(),
		WorkspaceID:  workspaceID,
		RelativePath: relativePath,
		Inspect: func() error {
			calls++
			if calls != 1 {
				inspected = authority.Fail("COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store")
			} else if ctx.Err() != nil {
				inspected = authority.Fail("WORKSPACE_MUTATION_CANCELLED", "native-workspace")
			} else if inspect != nil {
				inspected = inspect()
			}
			return inspected
		},
	})
	if err != nil {
		return classify(err)
	}
	if calls != 1 {
		return authority.Fail("COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store")
	}
	if ctx.Err() != nil {
		return authority.Fail("WORKSPACE_MUTATION_CANCELLED", "native-workspace")
	}
	return inspected
}

func (s *connectorObserver) Observe(ctx context.Context, params capabilityport.MutationObserveParams) (*mutation.ConnectorOutcome, error) {
	workspaceID := params.WorkspaceID
	relativePath := params.RelativePath

	if s == nil || s.records == nil || s.current == nil || !mutation.Identifier(workspaceID, 120) || !mutation.RelativePath(relativePath) {
		return nil, invalid()
	}
	if err := s.authorized(ctx, workspaceID, relativePath, nil); err != nil {
		return nil, err
	}
	record, _, err := s.retained.lookup()
	if err != nil {
		return nil, err
	}
	if record == nil {
		record, err = s.records.LoadMutation(ctx, s.owner.Identity())
		if err != nil {
			var other repoport.OtherKind
			if !errors.As(err, &other) || !other.ForeignTo(s.current.Client()) {
				return nil, storeUnavailable()
			}
			// A foreign command shares the key. Answer as for an absent edit
			// under the same final read guard.
			record = nil
		}
	}
	var response *mutation.ConnectorOutcome
	err = s.authorized(ctx, workspaceID, relativePath, func() error {
		record, publication, err := s.retained.inspect(record)
		if err != nil {
			return err
		}
		if record == nil {
			return authority.Fail("COMPUTER_MUTATION_OPERATION_NOT_FOUND", "operation-store")
		}
		b := record.Binding()
		if b.Connector.Client.Valid() && b.Connector.Client != s.current.Client() {
			return authority.Fail("COMPUTER_MUTATION_OPERATION_NOT_FOUND", "operation-store")
		}
		if _, err := mutation.Rehydrate(b, record.Phase(), record.Receipt(), record.Failure()); err != nil {
			return storeUnavailable()
		}
		if b.Identity != s.owner.Identity() || b.WorkspaceID != workspaceID || b.RelativePath != relativePath {
			return authority.Fail("COMPUTER_MUTATION_OPERATION_CONFLICT", "operation-store")
		}
		response = connectorResponse(b, mutation.OutcomeOf(record, publication))
		return nil
	})
	if err != nil {
		return nil, err
	}
	return response, nil
}
