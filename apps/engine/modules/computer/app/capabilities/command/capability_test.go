package command

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	"github.com/legrch/farol/tests/support/commandfixture"
)

// harness is the attempts over one ledger double. h.c is one read of them; a
// test that changes the journal or a dependency reads again.
type harness struct {
	l       *commandfixture.Ledger[*Attempt]
	d       Dependencies
	journal repo.ProcessJournal
	c       *call
	owned   commandfixture.Owned
	slot    *commandfixture.Slot
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	owned := commandfixture.NewOwned(t, nil, nil, false)
	l := commandfixture.NewLedger[*Attempt]()
	h := &harness{l: l, journal: &commandfixture.Journal{}, owned: owned,
		slot: &commandfixture.Slot{Id: 1, Served: commandfixture.Scope().Host, Live: true, Lease: commandfixture.ReadAuthority(owned.Clock, owned.Lease.Execution)}}
	records := &rootRecords{view: l}
	h.d = Dependencies{Writer: func() Writer { return WriterOf(records, h.journal) },
		Identity: func() client.ConnectorIdentity {
			return client.ConnectorIdentity{OwnerID: "owner", ComputerID: "computer", ProfileID: "profile"}
		},
		Clock: func() port.Clock { return owned.Clock }, Timers: commandfixture.Timers{}, Codec: commandfixture.Measured{},
		Lifetime: context.Background(), Slots: make(chan struct{}, 2), Valid: process.Identifier}
	h.c = h.call()
	return h
}

func (h *harness) capability() *Capability { return New(h.d) }

func (h *harness) call() *call {
	c, _ := h.capability().read()
	return c
}

// stage inserts a finished record of operation with attempt p.
func (h *harness) stage(operation string, p *Attempt, settled bool) {
	h.l.With(func(repo.LedgerHeld[*Attempt]) {
		h.l.Records[operation] = &commandfixture.Record[*Attempt]{Attempt: p, Settled: settled}
	})
}

// inspect reads p under the ledger gate, as a release may be writing it.
func (h *harness) inspect(p *Attempt) staged {
	var out staged
	h.l.With(func(repo.LedgerHeld[*Attempt]) { out = inspectAttempt(p) })
	return out
}

// rootRecords is a ledger view of the root, or the refusal to read it.
// once answers a second look with the refusal.
type rootRecords struct {
	view repo.Ledger[*Attempt]
	err  error
	once bool
	seen int
}

func (r *rootRecords) Processes() (repo.Ledger[*Attempt], error) {
	if r.seen++; r.once && r.seen > 1 {
		return nil, errors.New("a second look")
	}
	return r.view, r.err
}

// rootOver is the attempts over another owner's records, with a retirement
// refusal of its own.
func rootOver(h *harness, records *rootRecords) *Capability {
	d := h.d
	d.Writer = func() Writer { return WriterOf(records, h.journal) }
	d.Retirement = func() error { return errors.New("retired") }
	return New(d)
}

func TestWriterOfKeepsTheRecordsAndTheRepository(t *testing.T) {
	if got := WriterOf((*rootRecords)(nil), struct{ repo.ProcessJournal }{}); got != (Writer{}) {
		t.Fatal("an absent owner's records", got)
	}
	records, repository := &rootRecords{}, struct{ repo.ProcessJournal }{}
	if got := WriterOf(records, repository); got.Records != Records(records) || got.Repository != repo.ProcessJournal(repository) {
		t.Fatal("writer", got)
	}
}
