package process

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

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

func rootOver(h *connectorHarness, records *rootRecords) Root {
	return Root{Writer: func() Writer { return WriterOf(records, h.d.Journal) }, Identity: func() client.ConnectorIdentity { return client.ConnectorIdentity{OwnerID: "owner"} },
		Claim: h.d.Claim, Clock: func() port.Clock { return h.d.Clock }, Timers: h.d.Timers, Gate: h.d.Gate, Lifetime: h.d.Lifetime, Filter: h.d.Filter, Codec: h.d.Codec,
		Slots: h.d.Slots, Valid: h.d.Valid, Retirement: func() error { return errors.New("retired") }, WithTimeout: context.WithTimeout}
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

func TestDrainWithoutAnOwnerHasNothingToDo(t *testing.T) {
	root := Root{Valid: func(string) bool { return true }, WithTimeout: context.WithTimeout}
	if err := root.DrainProcesses(context.Background()); err != nil {
		t.Fatal("a composition without a ledger drained", err)
	}
	if d := root.dependencies(Writer{}, nil); d.Ledger != nil || d.Claim != nil || d.Valid == nil {
		t.Fatal(d)
	}
	if !root.CommandsEnded(context.Background(), 0) {
		t.Fatal("no owner runs a command")
	}
}

func TestAnUnreadableLedgerIsNeitherDrainedNorEnded(t *testing.T) {
	h := newConnectorHarness(t)
	for name, records := range map[string]*rootRecords{"refused": {err: errors.New("no view")}, "no view": {}} {
		root := rootOver(h, records)
		if err := root.DrainProcesses(context.Background()); err == nil || err.Error() != "retired" {
			t.Fatal(name, "an unreadable ledger was reported drained", err)
		}
		if root.CommandsEnded(context.Background(), 0) {
			t.Fatal(name, "commands nobody can count have ended")
		}
	}
}

// An owner with a ledger and no journal refuses its operations, as one without
// a ledger does, and still answers for the attempts it holds.
func TestAnOwnerWithoutAJournalRefusesAndStillCounts(t *testing.T) {
	h := newConnectorHarness(t)
	if !rootOver(h, &rootRecords{view: h.l}).Connector().ready() {
		t.Fatal("an owner with its journal is not ready")
	}
	h.d.Journal = nil
	h.stage("operation", Fixture{CollectionDone: make(chan struct{})}.Attempt(), false)
	root := rootOver(h, &rootRecords{view: h.l})
	if root.Connector().ready() {
		t.Fatal("an owner without a journal is ready")
	}
	if root.CommandsEnded(context.Background(), 0) {
		t.Fatal("a running command has ended")
	}
	bounded, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if err := root.DrainProcesses(bounded); err == nil || err.Error() != "retired" {
		t.Fatal("a running command was drained", err)
	}
}

// The ledger that was judged is the one that is asked: a second look could
// answer otherwise.
func TestADrainAndAnEndReadTheLedgerOnce(t *testing.T) {
	h := newConnectorHarness(t)
	h.stage("operation", Fixture{CollectionDone: make(chan struct{})}.Attempt(), false)
	records := &rootRecords{view: h.l, once: true}
	if rootOver(h, records).CommandsEnded(context.Background(), 0) || records.seen != 1 {
		t.Fatal("a running command has ended", records.seen)
	}
	bounded, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	records.seen = 0
	if err := rootOver(h, records).DrainProcesses(bounded); err == nil || records.seen != 1 {
		t.Fatal("a running command was drained", err, records.seen)
	}
}

// A wait lasts as long as it was given, and no wait asks about this moment.
func TestCommandsEndedWaitsWithinItsBound(t *testing.T) {
	h := newConnectorHarness(t)
	h.stage("operation", Fixture{CollectionDone: make(chan struct{})}.Attempt(), false)
	root := rootOver(h, &rootRecords{view: h.l})
	for _, within := range []time.Duration{0, 10 * time.Millisecond} {
		if root.CommandsEnded(context.Background(), within) {
			t.Fatal("a running command has ended", within)
		}
	}
}

func TestProcessEndIsReadOnlyInItsLifetimeAndWhereItWasObserved(t *testing.T) {
	h, p, _, capture := capturedFixture(t)
	if _, err := h.c.Retain(context.Background(), RetainCommand{OperationID: "operation", Attempt: p, Capture: capture}); err != nil {
		t.Fatal(err)
	}
	root := rootOver(h, &rootRecords{view: h.l})
	host := h.inspect(p).Result.Scope.Host
	reference := audit.Reference{OperationID: "operation", BuildID: host.BuildID, RuntimeID: host.RuntimeID}
	if fact, observed := root.ProcessEnd(context.Background(), reference); !observed || fact.OperationID != "operation" || fact.BuildID != host.BuildID || fact.RuntimeID != host.RuntimeID || fact.Details == nil || fact.Damaged {
		t.Fatal("the end", fact, observed)
	}
	reference.OperationID = "other"
	if _, observed := root.ProcessEnd(context.Background(), reference); observed {
		t.Fatal("an end nobody observed")
	}
	reference.OperationID = "operation"
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	root.Lifetime = ended
	if _, observed := root.ProcessEnd(context.Background(), reference); observed {
		t.Fatal("read after the lifetime")
	}
}

func TestAnObservedEndKeepsItsFactsAndReadableExcerpts(t *testing.T) {
	code := 2
	excerpt := processdomain.AuditExcerpt{State: "filtered", Text: "out"}
	end := processdomain.TerminalAudit{OperationID: "op", BuildID: "b", RuntimeID: "r", ExitCode: &code, ExitSignal: 9, RootWaited: true, OutputDrained: true,
		GroupCleanup: "confirmed", DescendantCleanup: "unknown", TimedOut: true, AuthorityLost: true}
	found := DetailsResult{Details: processdomain.AuditDetails{Command: excerpt, Stdout: excerpt, Stderr: excerpt}, Available: true}
	fact := factOf(end, found)
	want := audit.Facts{RootWaited: true, OutputDrained: true, GroupCleanup: "confirmed", DescendantCleanup: "unknown", TimedOut: true, AuthorityLost: true}
	if fact.OperationID != "op" || fact.BuildID != "b" || fact.RuntimeID != "r" || fact.Facts != want || *fact.ExitCode != 2 || fact.ExitSignal != 9 || fact.Damaged || fact.Details == nil || *fact.Details.Stdout.Text != "out" {
		t.Fatalf("%+v", fact)
	}
	found.Details.Stdout.State = "not-a-state"
	if fact = factOf(end, found); !fact.Damaged || fact.Details != nil {
		t.Fatalf("%+v", fact)
	}
	end.ExitCode, found.Available = nil, false
	fact = factOf(end, found)
	if fact.Damaged || fact.Details == nil || fact.ExitCode != nil {
		t.Fatalf("%+v", fact)
	}
	for _, value := range []audit.Excerpt{fact.Details.Command, fact.Details.Stdout, fact.Details.Stderr} {
		if value.State != "unavailable" || value.Reason == nil || *value.Reason != "filter_unavailable" || value.Text != nil {
			t.Fatal("details nobody can read", value)
		}
	}
}

func TestAnExcerptOmitsEmptyFields(t *testing.T) {
	got := excerptOf(processdomain.AuditExcerpt{State: "available", Text: "x"})
	if got.State != "available" || got.Reason != nil || got.Text == nil || *got.Text != "x" {
		t.Fatal("excerpt", got)
	}
}
