package process

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// connectorObservationAuthority must bind this immutable scope to its existing
// READ lease and current connector owner. WithSnapshot serializes the existing
// Computer/admission/connector owners and refuses stale host/settings generations,
// withdrawn or uncertain shared state, including a denial after inspect. Root
// must select the authenticated profile and exact lease's host; a scope DTO or a
// permissive callback grants no admission or native qualification. Do not nest a
// second host guard under a lease that already holds that guard.
// ConnectorScope, Binding and Deadline are immutable, synchronous, no-IO value
// observations. In particular, profile/host liveness is enforced by the existing
// connector owner INSIDE WithSnapshot, not inferred from ConnectorScope equality.
type connectorObservationAuthority interface {
	observationAuthority
	ConnectorScope() processdomain.ReadScope
}

func connectorLease(selected processdomain.ConnectorScope, lease capability.Execution) (*connectorExecution, error) {
	if lease == nil || !selected.Valid() {
		return nil, fail("PROCESS_INPUT_INVALID", false)
	}
	b := lease.Binding()
	if b.OwnerID != selected.OwnerID {
		return nil, authority.Fail("AUTHORITY_OWNER_MISMATCH", "task-grant")
	}
	return &connectorExecution{Execution: lease, selected: selected, binding: b, deadline: lease.Deadline()}, nil
}

// NewForConnector captures original provenance before Dispatch. Trusted root must
// supply the SAME scope to the existing reservation adapter and this constructor.
// There is no setter, restore path, new journal or retrospective identity binding.
func NewForConnector(operationID string, selected processdomain.ConnectorScope, lease capability.Execution, prepared client.Prepared, reservations repo.ProcessReservation, gate Gate, clock port.Clock) (*Service, error) {
	bound, err := connectorLease(selected, lease)
	if err != nil {
		return nil, err
	}
	s, err := New(operationID, bound, prepared, reservations, gate, clock)
	if err != nil {
		return nil, err
	}
	s.connector = &selected
	return s, nil
}

// Bind the original Computer selection to all original execution snapshots.
// This wrapper never admits, renews or changes the captured execution deadline.
type connectorExecution struct {
	capability.Execution
	selected processdomain.ConnectorScope
	binding  authority.Binding
	deadline time.Time
}

func (l *connectorExecution) WithSnapshot(ctx context.Context, participant string, inspect func(port.AccessSnapshot) error) error {
	calls := 0
	var inspected error
	err := l.Execution.WithSnapshot(ctx, participant, func(snapshot port.AccessSnapshot) error {
		calls++
		p, a := snapshot.Participant, snapshot.Approval
		if calls != 1 || l.Execution.Binding() != l.binding || !l.Execution.Deadline().Equal(l.deadline) {
			inspected = fail("PROCESS_ADMISSION_UNAVAILABLE", false)
		} else if p == nil || a == nil || p.Grant.ComputerID != l.selected.ComputerID || a.ComputerID != l.selected.ComputerID ||
			p.Grant.ComputerGeneration != l.selected.ComputerGeneration || a.Generation != l.selected.ComputerGeneration {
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
		return fail("PROCESS_ADMISSION_UNAVAILABLE", false)
	}
	return inspected
}

// newConnectorObserver maps a later current READ lifetime onto only s's retained
// connector child. It accepts no original identity; a service built by the ordinary
// constructor lacks provenance and cannot acquire it here.
func (s *Service) newConnectorObserver(current connectorObservationAuthority, workspace client.ObservationWorkspace) (*liveObserver, error) {
	if s == nil || s.connector == nil || s.clock == nil || current == nil || workspace == nil && !s.intent.Seal.Full {
		return nil, fail("PROCESS_INPUT_INVALID", false)
	}
	selected := current.ConnectorScope()
	if !selected.Valid() {
		return nil, fail("PROCESS_INPUT_INVALID", false)
	}
	original := *s.connector
	binding, deadline := current.Binding(), current.Deadline()
	if err := original.Readable(selected, binding); err != nil {
		return nil, err
	}
	now := s.clock.Now()
	if now.UnixMilli() <= 0 || now.UnixMilli() > 9007199254740991 || deadline.UnixMilli() <= 0 || deadline.UnixMilli() > 9007199254740991 ||
		!now.Before(deadline) || deadline.After(now.Add(authority.OrdinaryExecutionLifetime)) {
		return nil, authority.Fail("AUTHORITY_EXPIRED", "task-grant")
	}
	return &liveObserver{service: s, current: current, workspace: workspace, binding: binding, deadline: deadline, connector: &selected}, nil
}

// ObserveOver observes the physical workspace of one original seal through the
// native observer open builds over that workspace's identity.
func ObserveOver[W client.ObservationWorkspace](open func(client.ObservedWorkspace) (W, error)) func(processdomain.Seal) (client.ObservationWorkspace, error) {
	return func(seal processdomain.Seal) (client.ObservationWorkspace, error) {
		return open(client.ObservedWorkspace{WorkspaceID: seal.WorkspaceID, Root: seal.Root, RootIdentity: seal.RootIdentity})
	}
}
