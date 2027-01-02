package command

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/output"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	"github.com/legrch/farol/tests/support/commandfixture"
)

// harness is the attempts over one ledger double. h.c is one read of them; a
// test that changes the journal or a dependency reads again.
type harness struct {
	l       *commandfixture.Ledger[*Attempt]
	d       Deps
	journal repoport.ProcessJournal
	c       *call
	owned   commandfixture.Owned
	slot    *commandfixture.Slot
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	owned := commandfixture.NewOwned(t, nil, nil, false)
	l := commandfixture.NewLedger[*Attempt]()
	h := &harness{
		l:       l,
		journal: &commandfixture.Journal{},
		owned:   owned,
		slot: &commandfixture.Slot{
			Id:     1,
			Served: commandfixture.Scope().Host,
			Live:   true,
			Lease:  commandfixture.ReadAuthority(owned.Clock, owned.Lease.Execution),
		},
	}
	records := &rootRecords{view: l}
	h.d = Deps{
		Writer: writerStub(func() Writer { return WriterOf(records, h.journal) }),
		Identity: identityStub(func() clientport.ConnectorIdentity {
			return clientport.ConnectorIdentity{
				OwnerID:    "owner",
				ComputerID: "computer",
				ProfileID:  "profile",
			}
		}),
		Clock:    currentClockStub(func() clock.Clock { return owned.Clock }),
		Timers:   commandfixture.Timers{},
		Filter:   scalarStub{},
		Codec:    commandfixture.Measured{},
		Lifetime: context.Background(),
		Slots:    make(chan struct{}, 2),
	}
	h.c = h.call()
	return h
}

func (h *harness) capability() *Capability {
	return New(h.d)
}

func (h *harness) call() *call {
	c, _ := h.capability().read()
	return c
}

// stage inserts a finished record of operation with attempt p.
func (h *harness) stage(operation string, p *Attempt, settled bool) {
	h.l.WithGate(func(repoport.LedgerHeld[*Attempt]) {
		h.l.Records[operation] = &commandfixture.Record[*Attempt]{
			Attempt: p,
			Settled: settled,
		}
	})
}

// inspect reads p under the ledger gate, as a release may be writing it.
func (h *harness) inspect(p *Attempt) staged {
	var out staged
	h.l.WithGate(func(repoport.LedgerHeld[*Attempt]) { out = inspectAttempt(p) })
	return out
}

// rootRecords is a ledger view of the root, or the refusal to read it.
// once answers a second look with the refusal.
type rootRecords struct {
	view repoport.Ledger[*Attempt]
	err  error
	once bool
	seen int
}

func (r *rootRecords) Processes() (repoport.Ledger[*Attempt], error) {
	if r.seen++; r.once && r.seen > 1 {
		return nil, errors.New("a second look")
	}
	return r.view, r.err
}

// rootOver is the attempts over another owner's records, with a retirement
// refusal of its own.
func rootOver(h *harness, records *rootRecords) *Capability {
	d := h.d
	d.Writer = writerStub(func() Writer { return WriterOf(records, h.journal) })

	return New(d)
}

func TestWriterOfKeepsTheRecordsAndTheRepository(t *testing.T) {
	if got := WriterOf((*rootRecords)(nil), struct {
		repoport.ProcessJournal
	}{}); got != (Writer{}) {
		t.Fatal("an absent owner's records", got)
	}
	records, repository := &rootRecords{}, struct {
		repoport.ProcessJournal
	}{}
	if got := WriterOf(records, repository); got.Records != Records(records) || got.Repository != repoport.ProcessJournal(repository) {
		t.Fatal("writer", got)
	}
}

// unowned is the attempts of a composition without a mutation owner.
func unowned() *Capability {
	return New(Deps{Writer: writerStub(func() Writer { return Writer{} })})
}

// staged is the state of an attempt as the tests of this package set and read
// it. A nil channel stays nil.
type staged struct {
	Owner            capabilityport.Slot
	Generation       uint64
	Origin           process.ConnectorScope
	Service          capabilityport.Process
	Workspace        clientport.ObservationWorkspace
	Capturing        bool
	PublishAttempted bool
	Cancelling       bool
	CancelUnknown    bool
	Result           *process.Completion
	Publication      string
	PublicationDone  chan struct{}
	CancelDone       chan struct{}
	CollectionDone   chan struct{}
	CollectionErr    error
	AuditCommand     output.CommandExcerpt
	AuditDone        chan struct{}
}

// rawAttempt is a new attempt in the staged state.
func (f staged) rawAttempt() *Attempt {
	p := &Attempt{
		auditOnce: make(chan struct{}, 1),
		auditLock: make(chan struct{}, 1),
		auditDone: make(chan struct{}),
	}
	f.write(p)
	return p
}

// inspectAttempt is the attempt's state. The caller holds the ledger Gate.
func inspectAttempt(p *Attempt) staged {
	return staged{
		Owner:            p.owner,
		Generation:       p.generation,
		Origin:           p.execution.Origin,
		Service:          p.service,
		Workspace:        p.workspace,
		Capturing:        p.capturing,
		PublishAttempted: p.execution.Attempted,
		Cancelling:       p.cancelling,
		CancelUnknown:    p.cancelUnknown,
		Result:           p.execution.Result,
		Publication:      p.execution.Publication,
		PublicationDone:  p.publicationDone,
		CancelDone:       p.cancelDone,
		CollectionDone:   p.collectionDone,
		CollectionErr:    p.collectionErr,
		AuditCommand:     p.auditCommand,
		AuditDone:        p.auditDone,
	}
}

// editAttempt changes the attempt's state in place, writing only the fields
// change changed. The caller holds the ledger Gate.
func editAttempt(p *Attempt, change func(*staged)) {
	before := inspectAttempt(p)
	after := before
	change(&after)
	set(&p.owner, before.Owner, after.Owner)
	set(&p.generation, before.Generation, after.Generation)
	set(&p.execution.Origin, before.Origin, after.Origin)
	set(&p.service, before.Service, after.Service)
	set(&p.workspace, before.Workspace, after.Workspace)
	set(&p.capturing, before.Capturing, after.Capturing)
	set(&p.execution.Attempted, before.PublishAttempted, after.PublishAttempted)
	set(&p.cancelling, before.Cancelling, after.Cancelling)
	set(&p.cancelUnknown, before.CancelUnknown, after.CancelUnknown)
	set(&p.execution.Result, before.Result, after.Result)
	set(&p.execution.Publication, before.Publication, after.Publication)
	set(&p.publicationDone, before.PublicationDone, after.PublicationDone)
	set(&p.cancelDone, before.CancelDone, after.CancelDone)
	set(&p.collectionDone, before.CollectionDone, after.CollectionDone)
	set(&p.collectionErr, before.CollectionErr, after.CollectionErr)
	set(&p.auditCommand, before.AuditCommand, after.AuditCommand)
	set(&p.auditDone, before.AuditDone, after.AuditDone)
}

func set[T comparable](field *T, before, after T) {
	if before != after {
		*field = after
	}
}

func (f staged) write(p *Attempt) {
	p.owner, p.generation, p.execution.Origin, p.service, p.workspace = f.Owner, f.Generation, f.Origin, f.Service, f.Workspace
	p.capturing, p.execution.Attempted, p.cancelling, p.cancelUnknown = f.Capturing, f.PublishAttempted, f.Cancelling, f.CancelUnknown
	p.execution.Result, p.execution.Publication, p.publicationDone, p.cancelDone = f.Result, f.Publication, f.PublicationDone, f.CancelDone
	p.collectionDone, p.collectionErr, p.auditCommand = f.CollectionDone, f.CollectionErr, f.AuditCommand
	if f.AuditDone != nil {
		p.auditDone = f.AuditDone
	}
}

type identityStub func() clientport.ConnectorIdentity

func (f identityStub) Identity() clientport.ConnectorIdentity {
	return f()
}

type currentClockStub func() clock.Clock

func (f currentClockStub) CurrentClock() clock.Clock {
	return f()
}

type writerStub func() Writer

func (f writerStub) CommandWriter() Writer {
	return f()
}

type scalarStub struct{}

func (scalarStub) Mask(value string) (string, error) {
	return value, nil
}
