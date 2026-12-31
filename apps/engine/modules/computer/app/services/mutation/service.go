// Package mutation is the connector's mutation operations of one root, Mutate
// and Observe: it admits each attempt on the root's shared operation ledger and
// gives it its own engine.
package mutation

import (
	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
)

// The connector mutation operations: Mutate and Observe of the workspace
// write, edit and remove a live connector runs. Service is their root
// type, and the operations run on a Slotted of it. The per-attempt engine is a
// capability.MutationAttempt, which every attempt owns one of once it was
// constructed. Service holds no state of its own:
// every attempt lives on the shared operation ledger, reached through
// repo.Ledger, and composition may build a Service per call.

// Dependencies are the ports of the connector mutation operations.
// A missing Ledger, Clock, Engine or Valid makes every operation refuse.
type Dependencies struct {
	// Ledger is the root's operation ledger for mutation attempts. Its
	// admission claims the operation ID in the root's one claim set.
	Ledger repo.Ledger[*Attempt]
	// OwnerID, ComputerID and ProfileID are the root's identity.
	OwnerID, ComputerID, ProfileID string
	Engine                         capability.MutationEngine
	// Digester measures a request.
	Digester client.MutationDigester
	Clock    port.Clock
	// Valid accepts an operation, call or workspace identifier.
	Valid func(string) bool
	// Unavailable is the refusal of a read without a live slot.
	Unavailable func() error
}

// Service is the connector mutation operations over one root's ledger.
type Service struct{ d Dependencies }

// New returns the operations over d.
func New(d Dependencies) *Service { return &Service{d: d} }
