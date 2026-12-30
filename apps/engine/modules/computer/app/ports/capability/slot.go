package capability

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
)

// Slot is one live connector slot as the connector mutation and process
// paths use it: its host, publication and execution correlation, its
// execution admission and its host guard. Composition selects it for a
// socket; a request never does. Two Slot values are the same connector
// incarnation exactly when they are equal.
type Slot interface {
	// ConnectionID identifies the trusted client across reconnects.
	ConnectionID() string
	Host() connector.Host
	Publication() wire.Publication
	Execution() wire.Execution
	Binding() wire.Binding
	// Sealed is the slot's own approval ceiling, kept only to explain a
	// refusal its route already made; it never admits or widens anything.
	Sealed() authority.Approval
	// Commands is the participant level sealed when this connection opened.
	Commands() authority.Commands
	// Routed reports that the slot has an execution route of its root's
	// issuer, enough to admit a read.
	Routed() bool
	// Ready reports that the slot's host guard and execution route belong to
	// the root that serves it.
	Ready() bool
	// Admit admits one operation of kind on the slot's route. It is the
	// slot's only execution admission and renews nothing.
	Admit(context.Context, authority.Capability) (Execution, error)
	// Current runs inspect once with whether the slot's host guard is still
	// current, under that guard.
	Current(ctx context.Context, inspect func(bool) error) error
}
