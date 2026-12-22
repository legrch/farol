package boot

import (
	"cmp"
	"context"
	"maps"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/port"
	connectorsvc "github.com/legrch/farol/modules/computer/app/services/connector"
	"github.com/legrch/farol/modules/computer/app/services/execution"
	"github.com/legrch/farol/modules/computer/app/services/publication"
	selftestsvc "github.com/legrch/farol/modules/computer/app/services/selftest"
	"github.com/legrch/farol/modules/computer/app/services/session"
	processct "github.com/legrch/farol/modules/computer/contracts/process"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	connectordesktop "github.com/legrch/farol/modules/computer/desktop/connector"
	selftestdesktop "github.com/legrch/farol/modules/computer/desktop/selftest"
	"github.com/legrch/farol/modules/computer/domain/authority"
	connectordomain "github.com/legrch/farol/modules/computer/domain/connector"
	"github.com/legrch/farol/modules/computer/infra/admission"
	processinfra "github.com/legrch/farol/modules/computer/infra/process"
	selftestinfra "github.com/legrch/farol/modules/computer/infra/selftest"
	shellinfra "github.com/legrch/farol/modules/computer/infra/shell"
	codexclient "github.com/legrch/farol/modules/task/infra/clients/codex"
	"github.com/legrch/farol/transport/cli"
	"github.com/legrch/farol/transport/desktop"
)

// This file holds the Computer types that cannot share computer.go's one
// namespace type, with the connector and shell wiring over them.

// taskSelection is the Task selection a publication carries: the Codex
// authority and the optional read pair. The publication service keeps it
// opaque (until the Task peer replaces it, P10e); the Computer active bit
// and the journal and publication revisions are not its identity.
type taskSelection struct {
	codex *codexclient.AuthoritySnapshot
	read  *wire.TaskCodexReadSelection
}

// selectionOf is the Task selection a publication record carries, empty
// without a record. The selection is never mutated after Publish.
func selectionOf(known *publication.Known) taskSelection {
	selection, _ := known.Carried().(*taskSelection)
	return *cmp.Or(selection, &taskSelection{})
}

// computerConnector is the module connector beside the root parts it reads
// late: trusted composition assigns the mutation owner, the shell producer and
// the Codex read after the connector exists.
type computerConnector struct {
	*connectordesktop.Connector
	root      *ComputerIngress
	lifetime  context.Context
	mutations *SettingsMutationIngress
	processes port.ShellSelection
	codexRead *connectorCodexRead
}

// connectorSlot and connectorParts are one slot as the selected Codex read uses
// it: the slot's owner and route. The slot's identity is the module's.
type connectorSlot struct{ parts connectorParts }

func (s *connectorSlot) Attachment() *connectorParts { return &s.parts }

type connectorParts struct {
	owner *connectorsvc.Service
	route codexRoute
}

type codexRoute struct{ *connectordesktop.Route }

func (r codexRoute) admit(ctx context.Context, kind authority.Capability) (*execution.Lease, error) {
	return r.Admit(ctx, kind)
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
		Writer: s.writer, Shell: func() port.ShellSelection { return s.processes }, Reads: s.codexMethods,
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
func (s *computerConnector) writer() (w connectordesktop.Writer) {
	m := s.mutations
	if m == nil {
		return w
	}
	return connectordesktop.Writer{Records: m, Joined: m.computer == s.root,
		Repository: m.dependencies.Repository, Native: m.dependencies.Native, Digester: m.dependencies.Digester}
}

// codexMethods is the selected Codex read of one slot, sealed under the slot
// owner's current publication.
func (s *computerConnector) codexMethods(slot *connectordesktop.Slot) (map[string]desktop.Method, *connectordomain.CodexRead) {
	parts := slot.Attachment()
	selected := &connectorSlot{connectorParts{owner: parts.Owner, route: codexRoute{parts.Route}}}
	seal := s.codexReadSeal(selected)
	if seal == nil {
		return nil, nil
	}
	value := connectordesktop.CodexReadFromWire(seal.selection)
	return map[string]desktop.Method{selectedCodexReadMethod: s.selectedCodexReadRoute(selected, seal)}, &value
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

// connectorProcessRefusal is the refusal the shell launch composition returns.
func connectorProcessRefusal(code string) error {
	return &processct.Failure{Code: code, Outcome: "refused", Retry: "never"}
}

// Methods merges the host-pipe methods of the connector's adapters.
func (s *computerConnector) Methods() map[string]desktop.Method {
	if s == nil {
		return nil
	}
	methods := s.Connector.Methods()
	maps.Copy(methods, s.selfTestMethods())
	return methods
}

// selfTestMethods wires the self-test desktop adapter to the session's current
// slot and this root's self-test owners.
func (s *computerConnector) selfTestMethods() map[string]desktop.Method {
	return selftestdesktop.SelfTest{Slot: func(ctx context.Context) (*selftestdesktop.Slot, error) {
		out, err := s.Service.SelfTestSlot(ctx, session.SelfTestSlotQuery{})
		if err != nil {
			return nil, err
		}
		// The session service only ever hands out its own slots.
		return s.selfTest(out.Slot.(*connectordesktop.Slot)).Operations(), nil
	}}.Methods()
}

// selfTest is the self-test over slot of this connector. Everything is read
// from the root when called; a connector without its root has only the slot,
// which refuses.
func (s *computerConnector) selfTest(slot *connectordesktop.Slot) (c selftestdesktop.Connector) {
	if s == nil || s.root == nil {
		c.Slot = (*connectordesktop.Connector)(nil).SlotPort(slot)
		return c
	}
	c.Slot = s.SlotPort(slot)
	c.Owner = func() selftestdesktop.Owner { return s.mutations.selfTestOwner() }
	c.Joined = func() bool { return s.mutations != nil && s.mutations.computer == s.root }
	c.Identity = func() selftestsvc.Owner {
		return selftestsvc.Owner{OwnerID: s.root.ownerID, ProfileID: s.root.peer.ProfileId, ComputerID: s.root.computerID}
	}
	c.Confirm = func(ctx context.Context, current connectordomain.Execution) error {
		return s.CheckMutationSlot(ctx, slot, current)
	}
	c.Authority = func(ctx context.Context, publication connectordomain.Publication) error {
		return s.SettingsCurrent(ctx, publication)
	}
	c.Mutations, c.Processes = s.MutationConnector, s.ProcessConnector
	c.Launch = func() port.ShellSelection { return connectordesktop.SelectShell(s.processes) }
	c.Route = func() selftestdesktop.Route { return selfTestRoute(slot) }
	c.Bridge = selftestdesktop.Bridge{Failure: selftestinfra.Failure, FileRequest: selftestinfra.FileRequest, Outcome: selftestinfra.Outcome,
		Checks: func(w selftestdesktop.Workspace) selftestdesktop.Checker { return selftestinfra.Workspace(w) },
		Shell: func(config selftestdesktop.ShellConfig) selftestdesktop.Process {
			return selftestinfra.NewShell(selftestinfra.ShellConfig(config))
		}}
	return c
}

// selfTestRoute is the slot's route as it is now. Each selection copies the
// route again with the check's own workspace.
func selfTestRoute(slot *connectordesktop.Slot) selftestdesktop.Route {
	return selftestdesktop.Route{Native: slot.Attachment().Route.Workspace,
		Contract: func(ctx context.Context, workspace port.Workspace, binding port.TaskBinding, kind authority.Capability) (*workspacect.Contract, error) {
			return slot.Attachment().Route.Over(workspace).Contract(ctx, binding, kind)
		},
		Catalogue: func(ctx context.Context, workspace port.Workspace, binding port.TaskBinding) (*workspacect.Contract, error) {
			return slot.Attachment().Route.Over(workspace).Catalogue(ctx, binding)
		}}
}

const shellLaunchMaximumBytes = shellinfra.LaunchMaximumBytes

func shellLaunchRefusal() error { return connectorProcessRefusal("SHELL_LAUNCH_METADATA_INVALID") }

// Run owns descriptor 3 in this child, selected only by the explicit flag. No
// filename, alternate descriptor, stdin fallback or second read attempt exists.
// A bounded EOF read must finish before parsing or native composition.
func readShellLaunchPipe() ([]byte, error) {
	raw, err := cli.ReadPipe(3, "farol-shell-launch", time.Now().Add(2*time.Second), shellLaunchMaximumBytes)
	if err != nil {
		return nil, shellLaunchRefusal()
	}
	return raw, nil
}

func decodeShellLaunch(raw []byte, launch NativeLaunch) (*shellinfra.Config, error) {
	config, err := shellinfra.DecodeLaunch(raw, shellinfra.Launch{BuildID: BuildID, ProfileID: launch.Profile.ProfileID, HostLifetimeID: launch.HostLifetimeID,
		ChildLaunchID: launch.ChildLaunchID, Home: launch.Home, SettingsMutations: launch.SettingsMutations}, desktop.ValidID)
	if err != nil {
		return nil, shellLaunchRefusal()
	}
	return config, nil
}
