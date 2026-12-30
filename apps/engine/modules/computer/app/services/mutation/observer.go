package mutation

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// Observer allows the trusted root to supply a current read-only connector
// guard after reconnect. The original write lease is never replaced or renewed.
func (s *ConnectorService) Observer(current capability.CurrentMutationObservation) (*ConnectorObserver, error) {
	if s == nil || s.engine == nil {
		return nil, invalid()
	}
	reader, err := NewConnectorObserver(s.selected.ConnectorOwner, s.engine.repository, current)
	if err != nil {
		return nil, err
	}
	reader.retained = s.engine
	return reader, nil
}

type ConnectorObservation struct{ WorkspaceID, RelativePath string }

// ConnectorObserver reads retained metadata under current read authority. It
// has no executor, payload, Admit, Save or native mutation path. The response
// retains the journal's ORIGINAL origin, even under a later connector lifetime.
type ConnectorObserver struct {
	owner    ConnectorOwner
	records  ownerRecords
	current  capability.CurrentMutationObservation
	retained *Service
}

// NewConnectorObserver is for a cold owner without a retained attempt. Root must
// use the original service's Observer when that attempt exists: a disk reload
// must never upgrade its lost acknowledgement or memory-only publication.
func NewConnectorObserver(owner ConnectorOwner, records ownerRecords, current capability.CurrentMutationObservation) (*ConnectorObserver, error) {
	if !owner.valid() || records == nil || current == nil {
		return nil, invalid()
	}
	return &ConnectorObserver{owner: owner, records: records, current: current}, nil
}

func (s *ConnectorObserver) authorized(ctx context.Context, r ConnectorObservation, inspect func() error) error {
	if ctx == nil || ctx.Err() != nil {
		return authority.Fail("WORKSPACE_MUTATION_CANCELLED", "native-workspace")
	}
	calls := 0
	var inspected error
	err := s.current.WithMutationObservation(ctx, s.owner.identity(), r.WorkspaceID, r.RelativePath, func() error {
		calls++
		if calls != 1 {
			inspected = authority.Fail("COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store")
		} else if ctx.Err() != nil {
			inspected = authority.Fail("WORKSPACE_MUTATION_CANCELLED", "native-workspace")
		} else if inspect != nil {
			inspected = inspect()
		}
		return inspected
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

// lookup checks for a final answer before reading the journal.
func (s *Service) lookup() (*state.State, string, error) {
	if s == nil {
		return nil, "", nil
	}
	s.gate.Lock()
	defer s.gate.Unlock()
	if s.cleaning {
		return nil, "", authority.Fail("COMPUTER_MUTATION_IN_PROGRESS", "operation-store")
	}
	return s.attempt.Lookup()
}

// inspect reconciles a cold read with the attempt under its gate. A result
// retained while the load was in flight wins over the disk copy.
func (s *Service) inspect(loaded *state.State) (*state.State, string, error) {
	if s == nil {
		return loaded, "durable", nil
	}
	s.gate.Lock()
	defer s.gate.Unlock()
	if s.cleaning {
		return nil, "", authority.Fail("COMPUTER_MUTATION_IN_PROGRESS", "operation-store")
	}
	return s.attempt.Inspect(loaded)
}

func (s *ConnectorObserver) Observe(ctx context.Context, r ConnectorObservation) (*ConnectorResult, error) {
	if s == nil || s.records == nil || s.current == nil || !state.Identifier(r.WorkspaceID, 120) || !state.RelativePath(r.RelativePath) {
		return nil, invalid()
	}
	if err := s.authorized(ctx, r, nil); err != nil {
		return nil, err
	}
	record, _, err := s.retained.lookup()
	if err != nil {
		return nil, err
	}
	if record == nil {
		record, err = s.records.Load(ctx, s.owner.identity())
		if err != nil {
			return nil, storeUnavailable()
		}
	}
	var response *ConnectorResult
	err = s.authorized(ctx, r, func() error {
		record, publication, err := s.retained.inspect(record)
		if err != nil {
			return err
		}
		if record == nil {
			return authority.Fail("COMPUTER_MUTATION_OPERATION_NOT_FOUND", "operation-store")
		}
		b := record.Binding()
		if _, err := state.Restore(b, record.Phase(), record.Receipt(), record.Failure()); err != nil {
			return storeUnavailable()
		}
		if b.Identity != s.owner.identity() || b.WorkspaceID != r.WorkspaceID || b.RelativePath != r.RelativePath {
			return authority.Fail("COMPUTER_MUTATION_OPERATION_CONFLICT", "operation-store")
		}
		response = connectorResponse(b, resultOf(record, publication))
		return nil
	})
	if err != nil {
		return nil, err
	}
	return response, nil
}
