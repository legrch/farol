package write

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

func TestWriterOfKeepsEveryOwner(t *testing.T) {
	if got := WriterOf[Records](nil, false, nil, nil); got != (Writer{}) {
		t.Fatal("an absent owner", got)
	}
	var absent *struct{ Records }
	if got := WriterOf(absent, true, nil, nil); got != (Writer{}) {
		t.Fatal("an absent owner's records", got)
	}
	records := &struct{ Records }{}
	engine, digester := &struct{ capability.MutationEngine }{}, struct{ client.MutationDigester }{}
	got := WriterOf(records, true, engine, digester)
	if got.Records != Records(records) || !got.Joined || got.Engine != capability.MutationEngine(engine) || got.Digester != client.MutationDigester(digester) {
		t.Fatal("writer", got)
	}
}

func TestEditingAndServingTheRootAreDistinct(t *testing.T) {
	w := Writer{Joined: true}
	if w.Editing() || w.Serves() {
		t.Fatal("absent ledger")
	}
	w = Writer{Records: unreadRecords{}}
	if !w.Editing() || w.Serves() {
		t.Fatal("foreign ledger")
	}
	w.Joined = true
	if !w.Editing() || !w.Serves() {
		t.Fatal("joined ledger")
	}
}

// unreadRecords is a ledger whose views cannot be read.
type unreadRecords struct{ repo.ConnectorLedger }

func (unreadRecords) Mutations() (repo.Ledger[*Attempt], error) { return nil, errors.New("no view") }

// ownRecords is a ledger with the fake view of its edits.
type ownRecords struct {
	repo.ConnectorLedger
	view repo.Ledger[*Attempt]
}

func (r ownRecords) Mutations() (repo.Ledger[*Attempt], error) { return r.view, nil }

// editLedger is the view of one root's edits.
type editLedger struct {
	gate    sync.Mutex
	state   ledger.State
	records map[string]*editRecord
	claims  []string
	claim   error
}

type editRecord struct {
	attempt          *Attempt
	pending, settled bool
	failure          error
	rested           bool
}

// over are the attempts of a root whose own ledger is l.
func over(l *editLedger) *Capability {
	return New(Dependencies{Writer: func() Writer { return Writer{Records: ownRecords{view: l}, Joined: true} }})
}

func newLedger() *editLedger { return &editLedger{records: map[string]*editRecord{}} }

func (l *editLedger) Admit(_ context.Context, a repo.LedgerAdmission[*Attempt]) (ledger.Refusal, error) {
	refusal := ledger.Admitted
	l.With(func(held repo.LedgerHeld[*Attempt]) {
		if refusal = a.Decide(held); refusal == ledger.Admitted {
			l.records[a.OperationID] = &editRecord{attempt: a.Attempt, pending: true}
		}
	})
	if refusal != ledger.Admitted {
		return refusal, nil
	}
	l.claims = append(l.claims, a.OperationID)
	return refusal, l.claim
}

func (l *editLedger) With(fn func(repo.LedgerHeld[*Attempt])) {
	l.gate.Lock()
	defer l.gate.Unlock()
	fn(editHeld{ledger: l})
}

// editHeld answers what the attempts ask of a held ledger.
type editHeld struct {
	repo.LedgerHeld[*Attempt]
	ledger *editLedger
}

func (h editHeld) Attempt(id string) (*Attempt, bool) {
	r := h.ledger.records[id]
	if r == nil {
		return nil, false
	}
	return r.attempt, true
}

func (h editHeld) Entry(id string) ledger.Entry {
	r := h.ledger.records[id]
	return ledger.Entry{Phase: ledger.PhaseOf(r.pending, r.settled), Earlier: r.rested || r.attempt.Earlier(), Rested: r.rested}
}

func (h editHeld) Failure(id string) error { return h.ledger.records[id].failure }

func (h editHeld) Finish(id string, o ledger.Outcome) {
	r := h.ledger.records[id]
	r.failure, r.pending, r.settled = o.Failure, false, o.Settled
}

func (h editHeld) Settle(id string, settled bool) { h.ledger.records[id].settled = settled }

func (h editHeld) State() *ledger.State { return &h.ledger.state }

func (h editHeld) Len() int { return len(h.ledger.records) }

func requireCode(t *testing.T, err error, code string) {
	t.Helper()
	var marked *state.Boundary
	var failure *authority.Failure
	if !errors.As(err, &marked) || !errors.As(marked.Err, &failure) || failure.Code != code {
		t.Fatalf("got %v; want %s", err, code)
	}
}

func TestFixtureBuildsTheAttempt(t *testing.T) {
	engine := &struct{ capability.MutationAttempt }{}
	a := Fixture{Workspace: "work", Path: "note.md", Generation: 7, Engine: engine}.Attempt()
	if a.Workspace() != "work" || a.Path() != "note.md" || a.Generation() != 7 || a.Unran() || a.Earlier() || (*Attempt)(nil).Unran() || (*Attempt)(nil).Earlier() {
		t.Fatal("fixture attempt differs")
	}
}

// Fixture supplies ledger records without running the engine.
type Fixture struct {
	Workspace, Path string
	Generation      uint64
	Engine          capability.MutationAttempt
}

// Attempt is a new attempt in the fixture's state.
func (f Fixture) Attempt() *Attempt {
	return &Attempt{workspace: f.Workspace, path: f.Path, generation: f.Generation, engine: f.Engine}
}
