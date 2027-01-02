// Package write owns the attempts of the connector's edits on the root's
// operation ledger, their admission, outcome and settlement, and the home of the
// connector's session: the root's identity, its ledger and what it composes. It
// holds no state of its own: every attempt lives on the shared operation ledger,
// reached through repo.Ledger, and composition may build one per call.
package write

import (
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

// Records is the root's operation ledger: the connector's recovery ledger and
// the view its edits use.
type Records interface {
	repoport.ConnectorLedger
	Mutations() (repoport.Ledger[*Attempt], error)
}

// Writer is the root's mutation owner as it is now. The zero value is a
// composition without one.
type Writer struct {
	Records Records
	// Joined reports that the owner serves this connector's root.
	Joined   bool
	Engine   capabilityport.MutationEngine
	Digester clientport.MutationDigester
}

// Editing reports that the connector has an edit ledger. A foreign ledger
// still has to refuse edits that arrive on its route.
func (w Writer) Editing() bool {
	return w.Records != nil
}

// Serves reports whether this root can use the ledger.
func (w Writer) Serves() bool {
	return w.Editing() && w.Joined
}

// WriterOf is a mutation owner as the composing root reads it: its records,
// whether it serves that root, its engine and its digester. The zero records stay
// absent, so that every operation refuses them.
func WriterOf[R interface {
	comparable
	Records
}](records R, joined bool, engine capabilityport.MutationEngine, digester clientport.MutationDigester) Writer {
	var none R
	if records == none {
		return Writer{}
	}
	return Writer{
		Records:  records,
		Joined:   joined,
		Engine:   engine,
		Digester: digester,
	}
}

// Attempt is one original connector mutation: its target and, once
// constructed, its engine. The ledger Gate guards it.
type Attempt struct {
	client     identity.Client
	workspace  string
	path       string
	generation uint64
	// engine is nil for an attempt that never had one.
	engine capabilityport.MutationAttempt
	// repeat says that the journal held the operation under another binding
	// before this attempt, so the attempt retained nothing of it.
	repeat bool
}

// Client is the trusted client at admission, even for an early refusal.
func (a *Attempt) Client() identity.Client { return a.client }

// Earlier reports that the journal held the operation before this attempt.
func (a *Attempt) Earlier() bool {
	return a != nil && a.repeat
}

// Workspace and Path are the attempt's target; Generation is the Computer
// generation it was admitted under.
func (a *Attempt) Workspace() string { return a.workspace }

func (a *Attempt) Path() string { return a.path }

func (a *Attempt) Generation() uint64 { return a.generation }

// Unran reports an attempt that ended without ever having an engine, so the
// journal holds nothing of it.
func (a *Attempt) Unran() bool {
	return a != nil && a.engine == nil
}

// Deps are what the attempts and the home of one root's edits are made
// of. A function is read when it is called.
type Deps struct {
	Writer   func() Writer
	Identity func() clientport.ConnectorIdentity
	Shell    func() (capabilityport.ShellSelection, domain.NativeRefusalReason)
}

// Capability is the attempts of the edits over what one root holds, and the home
// its connector session's slot belongs to.
type Capability struct {
	d Deps
}

var (
	_ capabilityport.Writes    = (*Capability)(nil)
	_ clientport.ConnectorHome = (*Capability)(nil)
)

// New returns the attempts over d.
func New(d Deps) *Capability {
	return &Capability{d: d}
}

func (c *Capability) writer() Writer {
	if c.d.Writer == nil {
		return Writer{}
	}
	return c.d.Writer()
}

// view is the one read of the writer's ledger for the edits: nil without this
// root's own ledger or one that cannot be read.
func (c *Capability) view() repoport.Ledger[*Attempt] {
	w := c.writer()
	if !w.Serves() {
		return nil
	}
	view, err := w.Records.Mutations()
	if err != nil {
		return nil
	}
	return view
}
