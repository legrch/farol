package command

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	"github.com/legrch/farol/tests/support/commandfixture"
)

func TestDrainFencesUnsettledProcessesOnce(t *testing.T) {
	retired := errors.New("retired")
	h := newHarness(t)
	h.d.Retirement = func() error { return retired }
	c := h.capability()
	done := make(chan struct{})
	close(done)
	h.stage("settled", staged{CollectionDone: done}.Attempt(), true)
	if err := c.DrainProcesses(context.Background()); err != nil || !h.l.State.Draining || h.l.State.Frozen {
		t.Fatal("settled processes did not drain", err)
	}
	h.stage("unsettled", staged{CollectionDone: done}.Attempt(), false)
	if err := c.DrainProcesses(context.Background()); !errors.Is(err, retired) || !h.l.State.Frozen {
		t.Fatal("unsettled process passed retirement", err)
	}
	h.l.State.Retired = errors.New("earlier")
	if err := c.DrainProcesses(context.Background()); err != h.l.State.Retired {
		t.Fatal("a later drain replaced the first verdict", err)
	}
}

func TestDrainFencesAProcessWithoutACollector(t *testing.T) {
	h := newHarness(t)
	h.stage("operation", staged{}.Attempt(), true)
	if err := h.capability().DrainProcesses(context.Background()); commandfixture.FailureOf(t, err).Code != "PROCESS_OUTCOME_UNKNOWN" || h.l.State.Retired == nil {
		t.Fatal("collector-less process passed retirement", err)
	}
}

func TestDrainFencesWhenItsContextEnds(t *testing.T) {
	h := newHarness(t)
	h.stage("operation", staged{CollectionDone: make(chan struct{})}.Attempt(), true)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := h.capability().DrainProcesses(ctx); err == nil || !h.l.State.Frozen {
		t.Fatal("cancelled drain did not fence")
	}
}

func TestDrainStopsOriginalChildrenBeforeWaitingForSettlement(t *testing.T) {
	h := newHarness(t)
	first := commandfixture.NewOwned(t, nil, nil, true)
	second := commandfixture.NewOwned(t, nil, nil, true)
	requested := make(chan struct{}, 2)
	release := make(chan struct{})
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	for id, f := range map[string]commandfixture.Owned{"first": first, "second": second} {
		f.Child.BeforeCancel = func() { requested <- struct{}{}; <-release }
		p := staged{Service: f.S, CollectionDone: make(chan struct{})}.Attempt()
		h.stage(id, p, false)
	}
	drained := make(chan error, 1)
	go func() { drained <- h.capability().DrainProcesses(ctx) }()
	for range 2 {
		select {
		case <-requested:
		case <-ctx.Done():
			close(release)
			t.Fatal("one blocked stop prevented another")
		}
	}
	select {
	case <-drained:
		t.Fatal("drain returned before acknowledgement")
	default:
	}
	close(release)
	for id, r := range h.l.Records {
		<-r.Attempt.cancelDone
		h.l.With(func(held repo.LedgerHeld[*Attempt]) {
			held.Settle(repo.SettleParams{ID: id, Settled: true})
			close(r.Attempt.collectionDone)
		})
	}
	if err := <-drained; err != nil || first.Child.Cancels != 1 || second.Child.Cancels != 1 {
		t.Fatal("drain did not stop both children once", err)
	}
}

func TestDrainNeverRepeatsAnUnknownStop(t *testing.T) {
	h := newHarness(t)
	f := commandfixture.NewOwned(t, nil, nil, true)
	f.Child.CancelStatus = process.CancelStatusUnknown
	p := staged{Service: f.S, CollectionDone: make(chan struct{})}.Attempt()
	h.stage("operation", p, false)
	h.c.stopForDrain(t.Context(), p)
	close(p.collectionDone)
	if err := h.capability().DrainProcesses(t.Context()); err == nil || !p.cancelUnknown || f.Child.Cancels != 1 {
		t.Fatal("unknown stop was repeated or settled", err)
	}
}

func TestDrainWithoutAnOwnerHasNothingToDo(t *testing.T) {
	root := New(Deps{Valid: func(string) bool { return true }})
	if err := root.DrainProcesses(context.Background()); err != nil {
		t.Fatal("a composition without a ledger drained", err)
	}
	if c, err := root.read(); err != nil || c.d.Ledger != nil || c.d.Journal != nil || c.d.Valid == nil {
		t.Fatal(c.d, err)
	}
}

func TestAnUnreadableLedgerCannotDrain(t *testing.T) {
	h := newHarness(t)
	for name, records := range map[string]*rootRecords{"refused": {err: errors.New("no view")}, "no view": {}} {
		root := rootOver(h, records)
		if err := root.DrainProcesses(context.Background()); err == nil || err.Error() != "retired" {
			t.Fatal(name, "an unreadable ledger was reported drained", err)
		}
	}
}

// An owner with a ledger and no journal refuses its operations, as one without
// a ledger does, and still answers for the attempts it holds.
func TestAnOwnerWithoutAJournalRefusesAndStillCounts(t *testing.T) {
	h := newHarness(t)
	if !rootOver(h, &rootRecords{view: h.l}).Ready() {
		t.Fatal("an owner with its journal is not ready")
	}
	h.journal = nil
	h.stage("operation", staged{CollectionDone: make(chan struct{})}.Attempt(), false)
	root := rootOver(h, &rootRecords{view: h.l})
	if root.Ready() {
		t.Fatal("an owner without a journal is ready")
	}
	bounded, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if err := root.DrainProcesses(bounded); err == nil || err.Error() != "retired" {
		t.Fatal("a running command was drained", err)
	}
	// Nor does it publish a child's result.
	c, err := root.read()
	if err != nil {
		t.Fatal(err)
	}
	p := staged{CollectionDone: make(chan struct{})}.Attempt()
	if f := commandfixture.FailureOf(t, p.retain(context.Background(), c, "op")); f.Code != "PROCESS_UNAVAILABLE" || f.Unknown {
		t.Fatal("retained without a journal", f)
	}
}

// The ledger that was judged is the one that is asked: a second look could
// answer otherwise.
func TestADrainReadsTheLedgerOnce(t *testing.T) {
	h := newHarness(t)
	h.stage("operation", staged{CollectionDone: make(chan struct{})}.Attempt(), false)
	records := &rootRecords{view: h.l, once: true}
	bounded, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	records.seen = 0
	if err := rootOver(h, records).DrainProcesses(bounded); err == nil || records.seen != 1 {
		t.Fatal("a running command was drained", err, records.seen)
	}
}
