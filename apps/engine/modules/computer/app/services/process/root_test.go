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
)

// rootRecords is a ledger view of the root, or the refusal to read it.
type rootRecords struct {
	view repo.Ledger[*Attempt]
	err  error
}

func (r *rootRecords) Processes() (repo.Ledger[*Attempt], error) { return r.view, r.err }

func rootOver(h *connectorHarness, records *rootRecords) Root {
	return Root{Writer: func() Writer { return WriterOf(records, nil) }, Identity: func() client.ConnectorIdentity { return client.ConnectorIdentity{OwnerID: "owner"} },
		Clock: func() port.Clock { return h.d.Clock }, Timers: h.d.Timers, Gate: h.d.Gate, Lifetime: h.d.Lifetime, Filter: h.d.Filter, Codec: h.d.Codec,
		Slots: h.d.Slots, Valid: h.d.Valid, Retirement: func() error { return errors.New("retired") }, WithTimeout: context.WithTimeout}
}

func TestWriterOfKeepsTheRecordsAndTheRepository(t *testing.T) {
	if got := WriterOf((*rootRecords)(nil), struct{ repo.MutationRepository }{}); got != (Writer{}) {
		t.Fatal("an absent owner's records", got)
	}
	records, repository := &rootRecords{}, struct{ repo.MutationRepository }{}
	if got := WriterOf(records, repository); got.Records != Records(records) || got.Repository != repo.MutationRepository(repository) {
		t.Fatal("writer", got)
	}
}

func TestDrainWithoutAnOwnerHasNothingToDo(t *testing.T) {
	root := Root{Valid: func(string) bool { return true }, WithTimeout: context.WithTimeout}
	if err := root.DrainProcesses(context.Background()); err != nil {
		t.Fatal("a composition without a ledger drained", err)
	}
	if d := root.dependencies(); d.Ledger != nil || d.Claim != nil || d.Valid == nil {
		t.Fatal(d)
	}
	if !root.CommandsEnded(context.Background(), 0) {
		t.Fatal("no owner runs a command")
	}
}

func TestAnUnreadableLedgerIsNeitherDrainedNorEnded(t *testing.T) {
	h := newConnectorHarness(t)
	root := rootOver(h, &rootRecords{err: errors.New("no view")})
	if err := root.DrainProcesses(context.Background()); err == nil || err.Error() != "retired" {
		t.Fatal("an unreadable ledger was reported drained", err)
	}
	if root.CommandsEnded(context.Background(), 0) {
		t.Fatal("commands nobody can count have ended")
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
	host := p.result.Scope.Host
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
	excerpt := AuditExcerpt{State: "filtered", Text: "out"}
	end := TerminalAudit{OperationID: "op", BuildID: "b", RuntimeID: "r", ExitCode: &code, ExitSignal: 9, RootWaited: true, OutputDrained: true,
		GroupCleanup: "confirmed", DescendantCleanup: "unknown", TimedOut: true, AuthorityLost: true}
	found := DetailsResult{Details: AuditDetails{Command: excerpt, Stdout: excerpt, Stderr: excerpt}, Available: true}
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
	got := excerptOf(AuditExcerpt{State: "available", Text: "x"})
	if got.State != "available" || got.Reason != nil || got.Text == nil || *got.Text != "x" {
		t.Fatal("excerpt", got)
	}
}
