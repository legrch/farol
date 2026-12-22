package boot

import (
	"maps"

	"github.com/legrch/farol/modules/computer/desktop/check"
	connectordesktop "github.com/legrch/farol/modules/computer/desktop/connector"
	"github.com/legrch/farol/modules/computer/desktop/continuity"
	settingsdesktop "github.com/legrch/farol/modules/computer/desktop/settings"
	"github.com/legrch/farol/modules/computer/desktop/stop"
	"github.com/legrch/farol/transport/desktop"
)

// ownerMethods is the closed owner-publication and Settings-read surface.
// It creates no Chat, mutation, process, connector or Task capability.
func (s *ComputerIngress) ownerMethods() map[string]desktop.Method {
	reads := s.settingsReads().Methods()
	methods := map[string]desktop.Method{
		"computer.settings.list":     reads["computer.settings.list"],
		"computer.settings.inspect":  reads["computer.settings.inspect"],
		"computer.settings.search":   reads["computer.settings.search"],
		"computer.settings.snapshot": reads["computer.settings.snapshot"],
		"computer.continuity.status": continuity.ForOwner(s.continuityOwner).Methods()["computer.continuity.status"],
	}
	maps.Copy(methods, settingsdesktop.Authority{OwnerID: s.ownerID, ComputerID: s.computerID, Deactivate: s.Deactivate, Publish: s.Publish}.Methods())
	return methods
}

// Register all methods once before Server.New copies the registry. The holder
// selects only a route minted by this root's known publication+actual admission;
// body IDs and the presence of a registered read capability create no authority.
func (s *ComputerIngress) Methods() map[string]desktop.Method {
	methods := s.ownerMethods()
	maps.Copy(methods, stop.ForOwner(s.stopOwner).Methods())
	maps.Copy(methods, check.ForOwner(s.checkOwner).Methods())
	maps.Copy(methods, connectordesktop.Selected(s.peer, s.selectedRoute))
	maps.Copy(methods, s.intentDesktop().Methods())
	return methods
}
