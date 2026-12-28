package session

import (
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// SlotHandle names one slot by identity. A *Slot is a stable identity for the
// slot's whole life, so an operation compares a handle with the current slot
// by identity, never by the slot's binding or execution, which two slots can
// share. The handle reads only what Open wrote before the slot was reachable.
//
// It is temporary: the handlers that carry it still call code that is bound to
// the slot itself, and it goes when the mutation, process and self-test
// families take their own operations (P8, P9).
type SlotHandle interface {
	Binding() connector.Binding
	Execution() connector.Execution
}

var _ SlotHandle = (*Slot[struct{}])(nil)

// IdentityOf is the connector identity of the root's publication identity and
// the build, both read when called.
func IdentityOf(buildID func() string, identity func() authority.PublicationIdentity) func() client.ConnectorIdentity {
	return func() client.ConnectorIdentity {
		root := identity()
		return client.ConnectorIdentity{BuildID: buildID(), ProfileID: root.ProfileID, BackendGeneration: root.BackendGeneration,
			OwnerID: root.OwnerID, ComputerID: root.ComputerID}
	}
}
