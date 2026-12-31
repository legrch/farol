package process

import (
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// ObserveOver observes the physical workspace of one original seal through the
// native observer open builds over that workspace's identity.
func ObserveOver[W client.ObservationWorkspace](open func(client.ObservedWorkspace) (W, error)) func(processdomain.Seal) (client.ObservationWorkspace, error) {
	return func(seal processdomain.Seal) (client.ObservationWorkspace, error) {
		return open(client.ObservedWorkspace{WorkspaceID: seal.WorkspaceID, Root: seal.Root, RootIdentity: seal.RootIdentity})
	}
}
