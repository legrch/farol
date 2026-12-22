package boot

import (
	"context"
	"maps"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/port"
	connectordesktop "github.com/legrch/farol/modules/computer/desktop/connector"
	connectordomain "github.com/legrch/farol/modules/computer/domain/connector"
	"github.com/legrch/farol/modules/computer/infra/admission"
	processinfra "github.com/legrch/farol/modules/computer/infra/process"
	shellinfra "github.com/legrch/farol/modules/computer/infra/shell"
	"github.com/legrch/farol/transport/desktop"
)

// This file holds the Computer types that cannot share computer.go's one
// namespace type, with the connector and shell wiring over them.

// computerConnector is the module connector beside its root.
type computerConnector struct {
	*connectordesktop.Connector
	root     *ComputerIngress
	lifetime context.Context
}

// The one connector admission is constructed here, once per backend lifetime.
func newComputerConnector(ctx context.Context, root *ComputerIngress, journal port.ConnectorJournal, clock port.Clock, start func(context.Context, wire.ComputerConnectorBinding, map[string]desktop.Method) (port.ConnectorTransport, error), originalStop port.OriginalStopValidator, restriction port.StopRestriction) (*computerConnector, error) {
	if err := connectordesktop.Owned(root != nil); err != nil {
		return nil, err
	}
	s := &computerConnector{root: root}
	var err error
	s.Connector, err = connectordesktop.New(ctx, connectordesktop.Dependencies{
		Publications: root.root, Claims: root.claim,
		Identify: func() port.ConnectorIdentity {
			return port.ConnectorIdentity{BuildID: BuildID, ProfileID: root.peer.ProfileId, BackendGeneration: root.peer.BackendGeneration,
				OwnerID: root.ownerID, ComputerID: root.computerID}
		},
		Native: func() port.Workspace { return root.native },
		Status: func(ctx context.Context) (uint64, bool, error) {
			status, err := root.store.Status(ctx)
			return status.Generation, status.ApprovalPresent, err
		},
		Authority: func(ctx context.Context, publication connectordomain.Publication) (port.CurrentOwnerApproval, error) {
			return root.settingsAuthority(ctx, connectordesktop.PublicationToWire(publication))
		},
		Writer: s.writer, Shell: func() port.ShellSelection { return root.processes },
		Reads: func(slot *connectordesktop.Slot) (map[string]desktop.Method, *connectordomain.CodexRead) {
			return root.codexMethods(s.lifetime, slot)
		},
		Journal: journal, Clock: clock, Dial: start, Admission: admission.New(), OriginalStop: originalStop, Restriction: restriction,
		AuditFilter: processinfra.NewScalarFilter(), Observe: nativeProcessObservation, ValidRoot: validProfilePath,
	})
	if err != nil {
		return nil, err
	}
	s.lifetime = s.Connector.Lifetime
	return s, nil
}

// writer is the mutation owner as it is now.
func (s *computerConnector) writer() connectordesktop.Writer {
	records, joined, writes := s.root.mutations.Writer(s.root)
	return connectordesktop.Writer{Records: records, Joined: joined, Repository: writes.Repository, Native: writes.Native, Digester: writes.Digester}
}

func nativeProcessObservation(seal port.Seal) (port.ObservationWorkspace, error) {
	return processinfra.NewObservationWorkspace(port.ObservedWorkspace{
		WorkspaceID: seal.WorkspaceID, Root: seal.Root, RootIdentity: seal.RootIdentity})
}

// HoldPublication serializes publication IO with this root's host admission
// paths.
func (s *computerConnector) HoldPublication(fn func() error) error {
	return connectordesktop.Gate{Publications: s.root.root}.HoldPublication(fn)
}

// drainProcessesForRetirement drains the connector process operations for a
// native retirement; temporary until P10, when retirement wires the process
// service itself.
func (s *computerConnector) drainProcessesForRetirement(ctx context.Context) error {
	var drained *connectordesktop.Connector // a runtime without a connector has nothing to drain
	if s != nil {
		drained = s.Connector
	}
	return drained.DrainProcesses(ctx)
}

// Methods merges the host-pipe methods of the connector's adapters.
func (s *computerConnector) Methods() map[string]desktop.Method {
	if s == nil {
		return nil
	}
	methods := s.Connector.Methods()
	maps.Copy(methods, s.root.selfTest(s.Connector).Methods())
	return methods
}

// decodeShellLaunch decodes the inherited Shell metadata against what the host
// already fixed about this child.
func decodeShellLaunch(raw []byte, launch NativeLaunch) (*shellinfra.Config, error) {
	return shellinfra.DecodeLaunch(raw, shellinfra.Launch{BuildID: BuildID, ProfileID: launch.Profile.ProfileID, HostLifetimeID: launch.HostLifetimeID,
		ChildLaunchID: launch.ChildLaunchID, Home: launch.Home, SettingsMutations: launch.SettingsMutations}, desktop.ValidID)
}
