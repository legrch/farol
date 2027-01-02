package write

import (
	"context"
	"errors"
	"sync"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

func TestWriterOfKeepsEveryOwner(t *testing.T) {
	if got := WriterOf[Records](nil, false, nil, nil); got != (Writer{}) {
		t.Fatal("an absent owner", got)
	}
	var absent *struct {
		Records
	}
	if got := WriterOf(absent, true, nil, nil); got != (Writer{}) {
		t.Fatal("an absent owner's records", got)
	}
	records := &struct {
		Records
	}{}
	engine, digester := &struct {
		capabilityport.MutationEngine
	}{}, struct {
		clientport.MutationDigester
	}{}
	got := WriterOf(records, true, engine, digester)
	if got.Records != Records(records) || !got.Joined || got.Engine != capabilityport.MutationEngine(engine) || got.Digester != clientport.MutationDigester(digester) {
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
type unreadRecords struct {
	repoport.ConnectorLedger
}

func (unreadRecords) Mutations() (repoport.Ledger[*Attempt], error) {
	return nil, errors.New("no view")
}

// ownRecords is a ledger with the fake view of its edits.
type ownRecords struct {
	repoport.ConnectorLedger
	view repoport.Ledger[*Attempt]
}

func (r ownRecords) Mutations() (repoport.Ledger[*Attempt], error) {
	return r.view, nil
}

// editLedger is the view of one root's edits.
type editLedger struct {
	gate    sync.Mutex
	state   ledger.State
	records map[string]*editRecord
	claims  []string
	claim   error
}

type editRecord struct {
	attempt *Attempt
	pending bool
	settled bool
	failure error
	rested  bool
}

// over are the attempts of a root whose own ledger is l.
func over(l *editLedger) *Capability {
	return New(Deps{Writer: writerStub(func() Writer {
		return Writer{
			Records: ownRecords{view: l},
			Joined:  true,
		}
	})})
}

func newLedger() *editLedger {
	return &editLedger{records: map[string]*editRecord{}}
}

func (l *editLedger) AdmitOperation(_ context.Context, a repoport.LedgerAdmission[*Attempt]) (ledger.Refusal, error) {
	refusal := ledger.Admitted
	l.WithGate(func(held repoport.LedgerHeld[*Attempt]) {
		if refusal = a.Decide(held); refusal == ledger.Admitted {
			l.records[a.OperationID] = &editRecord{
				attempt: a.Attempt,
				pending: true,
			}
		}
	})
	if refusal != ledger.Admitted {
		return refusal, nil
	}
	l.claims = append(l.claims, a.OperationID)
	return refusal, l.claim
}

func (l *editLedger) WithGate(fn func(repoport.LedgerHeld[*Attempt])) {
	l.gate.Lock()
	defer l.gate.Unlock()
	fn(editHeld{ledger: l})
}

// editHeld answers what the attempts ask of a held ledger.
type editHeld struct {
	repoport.LedgerHeld[*Attempt]
	ledger *editLedger
}

func (h editHeld) Attempt(id string) *repoport.AttemptResult[*Attempt] {
	r := h.ledger.records[id]
	if r == nil {
		return nil
	}
	return &repoport.AttemptResult[*Attempt]{Value: r.attempt}
}

func (h editHeld) Entry(id string) ledger.Entry {
	r := h.ledger.records[id]
	owner := identity.ChatGPT
	if r.attempt != nil {
		owner = r.attempt.Client()
	}
	return ledger.Entry{
		Client:  owner,
		Phase:   ledger.PhaseOf(r.pending, r.settled),
		Earlier: r.rested || r.attempt.Earlier(),
		Rested:  r.rested,
	}
}

func (h editHeld) Failure(id string) error {
	return h.ledger.records[id].failure
}

func (h editHeld) Finish(p repoport.LedgerFinishParams) {
	r := h.ledger.records[p.ID]
	r.failure, r.pending, r.settled = p.Outcome.Failure, false, p.Outcome.Settled
}

func (h editHeld) Settle(p repoport.SettleParams) {
	h.ledger.records[p.ID].settled = p.Settled
}

func (h editHeld) State() *ledger.State {
	return &h.ledger.state
}

func (h editHeld) Len() int {
	return len(h.ledger.records)
}

func requireCode(t *testing.T, err error, code string) {
	t.Helper()
	var marked *domain.MutationBoundary
	var failure *domain.AuthorityFailure
	if !errors.As(err, &marked) || !errors.As(marked.Err, &failure) || failure.Code != code {
		t.Fatalf("got %v; want %s", err, code)
	}
}

func TestFixtureBuildsTheAttempt(t *testing.T) {
	engine := &struct {
		capabilityport.MutationAttempt
	}{}
	a := Fixture{
		Workspace:  "work",
		Path:       "note.md",
		Generation: 7,
		Engine:     engine,
	}.Attempt()
	if a.Workspace() != "work" || a.Path() != "note.md" || a.Generation() != 7 || a.Unran() || a.Earlier() || (*Attempt)(nil).Unran() || (*Attempt)(nil).Earlier() {
		t.Fatal("fixture attempt differs")
	}
}

// Fixture supplies ledger records without running the engine.
type Fixture struct {
	Workspace  string
	Path       string
	Generation uint64
	Engine     capabilityport.MutationAttempt
}

// Attempt is a new attempt in the fixture's state.
func (f Fixture) Attempt() *Attempt {
	return &Attempt{
		client:     identity.ChatGPT,
		workspace:  f.Workspace,
		path:       f.Path,
		generation: f.Generation,
		engine:     f.Engine,
	}
}

type identityStub func() clientport.ConnectorIdentity

func (f identityStub) Identity() clientport.ConnectorIdentity {
	return f()
}

type writerStub func() Writer

func (f writerStub) WriterName() Writer {
	return f()
}

type shellStub func() (capabilityport.ShellSelector, domain.NativeRefusalReason)

func (f shellStub) Shell() capabilityport.ShellResult {
	s, r := f()
	return capabilityport.ShellResult{
		Selection: s,
		Reason:    r,
	}
}
