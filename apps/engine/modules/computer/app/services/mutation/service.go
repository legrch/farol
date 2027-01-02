// Package mutation is the connector's mutation operations of one root, Mutate
// and Observe: each attempt is admitted on the root's shared operation ledger
// and given its own engine.
package mutation

import (
	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// The connector mutation operations: Mutate and Observe of the workspace
// write, edit and remove a live connector runs. Service is their root
// type, and the operations run on a Slotted of it. The per-attempt engine is a
// capability.MutationAttempt, which every attempt owns one of once it was
// constructed. Service holds no state of its own, and composition may build a
// Service per call.

// Deps are the ports of the connector mutation operations. A function is
// read at the call. A missing Writes, Identity, Clock, Engine or Valid makes
// every operation refuse.
type Deps struct {
	// Writes are the attempts on the root's operation ledger.
	Writes capabilityport.Writes
	// Identity is the root's identity.
	Identity func() clientport.ConnectorIdentity
	// Engine and Digester are the root's write owners; the digester measures a
	// request.
	Engine   func() capabilityport.MutationEngine
	Digester func() clientport.MutationDigester
	Clock    func() clock.Clock
	// Valid accepts an operation, call or workspace identifier.
	Valid func(string) bool
	// Unavailable is the refusal of a read without a live slot.
	Unavailable func() error
}

// Service is the connector mutation operations over one root's ledger.
type Service struct {
	d Deps
}

// New returns the operations over d.
func New(d Deps) *Service {
	return &Service{d: d}
}

// Slotted is the operations on one live slot. It is made for one request and
// never stored: the slot is what composition serves, never what a caller names.
type Slotted struct {
	c    *Service
	slot capabilityport.Slot
}

// For binds the slot the operations of one request run on.
func For(c *Service, slot capabilityport.Slot) Slotted {
	return Slotted{
		c:    c,
		slot: slot,
	}
}

// ready is the engine of one call, where the operations have everything they
// need.
func (c *Service) ready() (capabilityport.MutationEngine, bool) {
	if c == nil || c.d.Writes == nil || c.d.Identity == nil || c.d.Clock == nil || c.d.Engine == nil || c.d.Valid == nil || !c.d.Writes.Ready() {
		return nil, false
	}
	engine := c.d.Engine()
	return engine, engine != nil && c.d.Clock() != nil
}

// settled is a durable terminal result.
func settled(out *mutation.ConnectorOutcome, err error) bool {
	return err == nil && out != nil && out.Publication == "durable" && (out.Phase == "completed" || out.Phase == "failed")
}
