// Package command owns the attempts of the connector's commands on the root's
// operation ledger: their admission, their live objects, collection,
// publication, release, drain and how each command ended. The ledger's Gate
// guards the attempts. The lock order is a host guard, then the ledger, then
// the gate of one command.
package command

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/output"
)

// Records is the part of the root's operation ledger its commands use.
type Records interface {
	Processes() (repoport.Ledger[*Attempt], error)
}

// Writer is the root's mutation owner as its commands use it now. The zero
// value is a composition without one.
type Writer struct {
	Records Records
	// Repository is the journal of the root's commands. Without it they refuse,
	// and the records still answer for the attempts they hold.
	Repository repoport.ProcessJournal
}

// WriterOf is a mutation owner as the composing root reads it. The zero records
// stay absent, so that every operation refuses them.
func WriterOf[R interface {
	comparable
	Records
}](records R, repository repoport.ProcessJournal) Writer {
	var none R
	if records == none {
		return Writer{}
	}
	return Writer{
		Records:    records,
		Repository: repository,
	}
}

var errNoView = errors.New("the ledger of the commands has no view")

// view is the ledger of the commands, nil without an owner. An owner whose
// ledger cannot be read, or that answers without one, may still hold attempts.
func (w Writer) view() (repoport.Ledger[*Attempt], error) {
	if w.Records == nil {
		return nil, nil
	}
	view, err := w.Records.Processes()
	if err == nil && view == nil {
		return nil, errNoView
	}
	return view, err
}

// Deps are what the attempts of one root's commands are made of. A
// function is read when it is called.
type Deps struct {
	Writer func() Writer
	// Identity is the root's, asked only where a ledger is there.
	Identity func() clientport.ConnectorIdentity
	Clock    func() clock.Clock
	Timers   clientport.Timers
	// Lifetime is the backend lifetime: collection and publication of an
	// original child outlive every request. No end is read after it.
	Lifetime context.Context
	// Filter projects audit text; nil makes audit text unavailable.
	Filter output.Filter
	// Codec measures audit details; nil withholds every text.
	Codec clientport.AuditCodec
	// Slots bounds the audit workers shared by command and terminal
	// projection.
	Slots chan struct{}
	// Valid accepts an operation or handle identifier.
	Valid func(string) bool
	// Retirement is the refusal a failed drain leaves on the ledger.
	Retirement func() error
}

// Capability is the attempts of the commands over what one root holds.
type Capability struct {
	d Deps
}

var (
	_ capabilityport.Commands = (*Capability)(nil)
	_ peerport.ProcessEnds    = (*Capability)(nil)
)

// New returns the attempts over d.
func New(d Deps) *Capability {
	return &Capability{d: d}
}

// call is one read of the ledger. What a public method answers keeps it for its
// life, so that the ledger which was judged is the one that is asked.
type call struct {
	d bound
}

// bound is the dependencies with that ledger, its journal and the clock. Without
// a ledger all three are absent.
type bound struct {
	Deps
	Ledger  repoport.Ledger[*Attempt]
	Journal repoport.ProcessJournal
	Clock   clock.Clock
}

// read is the one read of the ledger. Its error says that an owner has a ledger
// nobody can read; the call then holds none.
func (r *Capability) read() (*call, error) {
	var w Writer
	if r.d.Writer != nil {
		w = r.d.Writer()
	}
	view, err := w.view()
	if err != nil || view == nil {
		return &call{bound{Deps: r.d}}, err
	}
	return &call{bound{
		Deps:    r.d,
		Ledger:  view,
		Journal: w.Repository,
		Clock:   r.d.Clock(),
	}}, nil
}

// ready reports that the call holds a ledger and a journal.
func (c *call) ready() bool {
	return c.d.Ledger != nil && c.d.Journal != nil
}

func (c *call) valid(id string) bool {
	return c.d.Valid != nil && c.d.Valid(id)
}

func refuse(code string) error {
	return &domain.ProcessFailure{Code: code}
}

func uncertain() error {
	return &domain.ProcessFailure{
		Code:    "PROCESS_OUTCOME_UNKNOWN",
		Unknown: true,
	}
}
