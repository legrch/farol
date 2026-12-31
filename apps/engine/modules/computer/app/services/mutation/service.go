// Package mutation is the connector's mutation operations of one root, Mutate
// and Observe: it admits each attempt on the root's shared operation ledger and
// gives it its own engine.
package mutation

import (
	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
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

// Attempt is one original connector mutation: its target and, once
// constructed, its engine. The ledger Gate guards it.
type Attempt struct {
	workspace, path string
	generation      uint64
	// engine is nil for an attempt that never had one.
	engine capability.MutationAttempt
	// repeat says that the journal held the operation under another binding
	// before this attempt, so the attempt retained nothing of it.
	repeat bool
}

// Earlier reports that the journal held the operation before this attempt.
func (a *Attempt) Earlier() bool { return a != nil && a.repeat }

// Workspace and Path are the attempt's target; Generation is the Computer
// generation it was admitted under.
func (a *Attempt) Workspace() string { return a.workspace }

func (a *Attempt) Path() string { return a.path }

func (a *Attempt) Generation() uint64 { return a.generation }

// Unran reports an attempt that ended without ever having an engine, so the
// journal holds nothing of it.
func (a *Attempt) Unran() bool { return a != nil && a.engine == nil }

// Engine is the attempt's engine, nil for none or a nil attempt.
func (a *Attempt) Engine() capability.MutationAttempt {
	if a == nil {
		return nil
	}
	return a.engine
}

// Unsettled is an error after the engine was entered: it may have admitted or
// completed an effect before the error, so only its retained result can
// settle the attempt; a typed policy error alone cannot.
type Unsettled struct{ Cause error }

func (e *Unsettled) Error() string { return "connector_mutation_unsettled" }

func (e *Unsettled) Unwrap() error { return e.Cause }

// Boundary marks an error the mutation contract maps at its boundary, as it
// maps the engine's own errors. Every other error passes it unchanged.
type Boundary struct{ Err error }

func (e *Boundary) Error() string {
	if e.Err == nil {
		return "connector_mutation_boundary"
	}
	return e.Err.Error()
}

func (e *Boundary) Unwrap() error { return e.Err }

func bounded(code, source string) error { return &Boundary{Err: authority.Fail(code, source)} }

func invalidRequest() error { return bounded("COMPUTER_INVALID_REQUEST", "contract") }

func outcomeUnknown() error { return bounded("WORKSPACE_MUTATION_OUTCOME_UNKNOWN", "operation-store") }

// Slotted is the operations on one live slot. It is made for one request and
// never stored: the slot is what composition serves, never what a caller names.
type Slotted struct {
	c    *Service
	slot capability.Slot
}

// For binds the slot the operations of one request run on.
func For(c *Service, slot capability.Slot) Slotted { return Slotted{c: c, slot: slot} }

func (c *Service) ready() bool {
	return c != nil && c.d.Ledger != nil && c.d.Clock != nil && c.d.Engine != nil && c.d.Valid != nil
}

// settled is a durable terminal result.
func settled(out *state.ConnectorOutcome, err error) bool {
	return err == nil && out != nil && out.Publication == "durable" && (out.Phase == "completed" || out.Phase == "failed")
}
