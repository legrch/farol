package boot

import (
	"context"

	"github.com/legrch/farol/modules/computer/app/port"
	selftestsvc "github.com/legrch/farol/modules/computer/app/services/selftest"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	connectordesktop "github.com/legrch/farol/modules/computer/desktop/connector"
	selftestdesktop "github.com/legrch/farol/modules/computer/desktop/selftest"
	"github.com/legrch/farol/modules/computer/domain/authority"
	connectordomain "github.com/legrch/farol/modules/computer/domain/connector"
	selftestinfra "github.com/legrch/farol/modules/computer/infra/selftest"
)

// selfTest is the self-test over slot of this connector. Everything is read
// from the root when called; a connector without its root has only the slot,
// which refuses.
func (s *computerConnector) selfTest(slot *connectorSlot) (c selftestdesktop.Connector) {
	c.Slot = connectorSlotPort{slot: slot, s: s}
	if s == nil || s.root == nil {
		return c
	}
	c.Owner = func() selftestdesktop.Owner { return s.mutations.selfTestOwner() }
	c.Joined = func() bool { return s.mutations != nil && s.mutations.computer == s.root }
	c.Identity = func() selftestsvc.Owner {
		return selftestsvc.Owner{OwnerID: s.root.ownerID, ProfileID: s.root.peer.ProfileId, ComputerID: s.root.computerID}
	}
	c.Confirm = func(ctx context.Context, current connectordomain.Execution) error {
		return s.checkMutationSlot(ctx, slot, current)
	}
	c.Authority = func(ctx context.Context, publication connectordomain.Publication) error {
		_, err := s.root.settingsAuthority(ctx, connectordesktop.PublicationToWire(publication))
		return err
	}
	c.Mutations, c.Processes = s.mutationConnector, s.processConnector
	c.Launch = func() port.ShellSelection { return shellSelection(s.processes) }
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
func selfTestRoute(slot *connectorSlot) selftestdesktop.Route {
	over := func(workspace port.Workspace) *ComputerRoute {
		selected := *slot.Attachment().route
		selected.workspace = workspace
		return &selected
	}
	return selftestdesktop.Route{Native: slot.Attachment().route.workspace,
		Contract: func(ctx context.Context, workspace port.Workspace, binding port.TaskBinding, kind authority.Capability) (*workspacect.Contract, error) {
			return over(workspace).selectContract(ctx, binding, kind)
		},
		Catalogue: func(ctx context.Context, workspace port.Workspace, binding port.TaskBinding) (*workspacect.Contract, error) {
			return over(workspace).selectCatalogueContract(ctx, binding)
		}}
}
