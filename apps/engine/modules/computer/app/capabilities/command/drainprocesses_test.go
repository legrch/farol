package command

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	"github.com/legrch/farol/tests/support/commandfixture"
)

func TestDrainFencesUnsettledProcessesOnce(t *testing.T) {
	retired := mutation.ProcessRetirement()
	h := newHarness(t)

	c := h.capability()
	done := make(chan struct{})
	close(done)
	h.stage("settled", staged{
		Origin:         commandfixture.Scope(),
		CollectionDone: done,
	}.Attempt(), true)
	if err := c.DrainProcesses(context.Background()); err != nil || !h.l.State.Draining || h.l.State.Frozen {
		t.Fatal("settled processes did not drain", err)
	}
	h.stage("unsettled", staged{
		Origin:         commandfixture.Scope(),
		CollectionDone: done,
	}.Attempt(), false)
	if err := c.DrainProcesses(context.Background()); !reflect.DeepEqual(err, retired) || !h.l.State.Frozen {
		t.Fatal("unsettled process passed retirement", err)
	}
	h.l.State.Retired = errors.New("earlier")
	if err := c.DrainProcesses(context.Background()); err != h.l.State.Retired {
		t.Fatal("a later drain replaced the first verdict", err)
	}
}

func TestDrainFencesAProcessWithoutACollector(t *testing.T) {
	h := newHarness(t)
	h.stage("operation", staged{Origin: commandfixture.Scope()}.Attempt(), true)
	if err := h.capability().DrainProcesses(context.Background()); !reflect.DeepEqual(err, mutation.ProcessRetirement()) || h.l.State.Retired == nil {
		t.Fatal("collector-less process passed retirement", err)
	}
}

func TestDrainFencesWhenItsContextEnds(t *testing.T) {
	h := newHarness(t)
	h.stage("operation", staged{
		Origin:         commandfixture.Scope(),
		CollectionDone: make(chan struct{}),
	}.Attempt(), true)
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
	for id, f := range map[string]commandfixture.Owned{
		"first":  first,
		"second": second,
	} {
		f.Child.BeforeCancel = func() { requested <- struct{}{}; <-release }
		origin := commandfixture.Scope()
		if id == "second" {
			origin.Host.Client = identity.ClaudeLocal
			origin.ConnectionID = origin.Host.ConnectionID()
		}
		p := staged{
			Origin:         origin,
			Service:        f.S,
			CollectionDone: make(chan struct{}),
		}.Attempt()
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
		h.l.WithGate(func(held repoport.LedgerHeld[*Attempt]) {
			held.Settle(repoport.SettleParams{
				ID:      id,
				Settled: true,
			})
			close(r.Attempt.collectionDone)
		})
	}
	if !h.l.State.DrainingChatGPT || !h.l.State.DrainingClaudeLocal {
		t.Error("global drain omitted a client")
	}
	if err := <-drained; err != nil || first.Child.Cancels != 1 || second.Child.Cancels != 1 {
		t.Fatal("drain did not stop both children once", err)
	}
}

func TestDrainNeverRepeatsAnUnknownStop(t *testing.T) {
	h := newHarness(t)
	f := commandfixture.NewOwned(t, nil, nil, true)
	f.Child.CancelStatus = process.CancelStatusUnknown
	p := staged{
		Origin:         commandfixture.Scope(),
		Service:        f.S,
		CollectionDone: make(chan struct{}),
	}.Attempt()
	h.stage("operation", p, false)
	h.c.stopForDrain(t.Context(), p)
	close(p.collectionDone)
	h.l.WithGate(func(held repoport.LedgerHeld[*Attempt]) {
		batch := collectDrain(held, p.Client())
		if len(batch.live) != 1 || verifyDrain(held, p.Client()) || held.State().Retired != nil {
			t.Fatal("an unknown stop escaped its client or retired the ledger")
		}
	})
	if err := h.capability().DrainProcesses(t.Context()); err == nil || !p.cancelUnknown || f.Child.Cancels != 1 {
		t.Fatal("unknown stop was repeated or settled", err)
	}
}

func TestDrainWithoutAnOwnerHasNothingToDo(t *testing.T) {
	root := New(Deps{})
	if err := root.DrainProcesses(context.Background()); err != nil {
		t.Fatal("a composition without a ledger drained", err)
	}
	if c, err := root.read(); err != nil || c.d.Ledger != nil || c.d.Journal != nil {
		t.Fatal(c.d, err)
	}
}

func TestAnUnreadableLedgerCannotDrain(t *testing.T) {
	h := newHarness(t)
	for name, records := range map[string]*rootRecords{
		"refused": {err: errors.New("no view")},
		"no view": {},
	} {
		root := rootOver(h, records)
		if err := root.DrainProcesses(context.Background()); err == nil || !reflect.DeepEqual(err, mutation.ProcessRetirement()) {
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
	h.stage("operation", staged{
		Origin:         commandfixture.Scope(),
		CollectionDone: make(chan struct{}),
	}.Attempt(), false)
	root := rootOver(h, &rootRecords{view: h.l})
	if root.Ready() {
		t.Fatal("an owner without a journal is ready")
	}
	bounded, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if err := root.DrainProcesses(bounded); err == nil || !reflect.DeepEqual(err, mutation.ProcessRetirement()) {
		t.Fatal("a running command was drained", err)
	}
	// Nor does it publish a child's result.
	c, err := root.read()
	if err != nil {
		t.Fatal(err)
	}
	p := staged{
		Origin:         commandfixture.Scope(),
		CollectionDone: make(chan struct{}),
	}.Attempt()
	if f := commandfixture.FailureOf(t, p.retain(context.Background(), c, "op")); f.Code != "PROCESS_UNAVAILABLE" || f.Unknown {
		t.Fatal("retained without a journal", f)
	}
}

// The ledger that was judged is the one that is asked: a second look could
// answer otherwise.
func TestADrainReadsTheLedgerOnce(t *testing.T) {
	h := newHarness(t)
	h.stage("operation", staged{
		Origin:         commandfixture.Scope(),
		CollectionDone: make(chan struct{}),
	}.Attempt(), false)
	records := &rootRecords{
		view: h.l,
		once: true,
	}
	bounded, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	records.seen = 0
	if err := rootOver(h, records).DrainProcesses(bounded); err == nil || records.seen != 1 {
		t.Fatal("a running command was drained", err, records.seen)
	}
}

func TestDrainRefusesAnUnreadableClientEvenAfterSettlement(t *testing.T) {
	h := newHarness(t)
	done := make(chan struct{})
	close(done)
	h.stage("unknown", staged{CollectionDone: done}.Attempt(), true)
	if err := h.capability().DrainProcesses(t.Context()); err == nil || h.l.State.Retired == nil {
		t.Fatal("a command with no admission client passed retirement")
	}
}

func TestDrainStopsAChildDisclosedAfterCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.journal = &commandfixture.Publisher{
			Journal: commandfixture.Journal{Reservation: h.owned.R},
			Digest:  strings.Repeat("c", 64),
			L:       &h.l.Held,
		}
		ctx, end := context.WithCancel(t.Context())
		defer end()
		cmd := attempted(h, "operation")
		cmd.End = end
		c := h.capability()
		start, err := c.Begin(ctx, cmd)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := start.Originate(commandfixture.Scope()); err != nil {
			t.Fatal(err)
		}
		entered := make(chan struct{})
		h.owned.Launch.After = func() {
			close(entered)
			<-ctx.Done()
		}
		result := make(chan error, 1)
		go func() {
			_, err := start.Run(ctx, capabilityport.RunParams{Process: h.owned.S})
			result <- err
		}()
		<-entered
		if err := c.DrainProcesses(t.Context()); err != nil {
			t.Fatal(err)
		}
		commandfixture.Unknown(t, <-result)
		synctest.Wait()
		r := h.l.Records["operation"]
		if h.owned.Child.Cancels != 1 || h.owned.Child.Waits.Load() != 1 || !r.Settled || r.Attempt.Publication() == "" || !h.l.State.DrainingChatGPT {
			t.Fatal("the late child was not stopped and collected once")
		}
	})
}

func TestDrainChecksOnlyItsClientUntilGlobalRetirement(t *testing.T) {
	h := newHarness(t)
	p := staged{
		Origin:         commandfixture.Scope(),
		CollectionDone: make(chan struct{}),
		CancelUnknown:  true,
	}.Attempt()
	close(p.collectionDone)
	h.stage("operation", p, true)
	h.l.WithGate(func(held repoport.LedgerHeld[*Attempt]) {
		batch := collectDrain(held, identity.ClaudeLocal)
		if len(batch.pending) != 0 || !verifyDrain(held, identity.ClaudeLocal) || verifyDrain(held, identity.ChatGPT) {
			t.Fatal("a lost stop answer crossed clients")
		}
		if held.State().Retired != nil || held.State().Draining || held.State().Frozen || held.State().DrainingFor(identity.ChatGPT) || !held.State().DrainingFor(identity.ClaudeLocal) {
			t.Fatal("client collection changed global retirement")
		}
	})
	if err := h.capability().DrainProcesses(t.Context()); err == nil || h.l.State.Retired == nil {
		t.Fatal("global retirement missed the lost stop answer")
	}
}

func TestDrainWaitsForInputAndRefusesNewOwnerStopsAndInput(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, p, child := stopFixture(t)
		p.inputOpen = true
		p.collectionDone = make(chan struct{})
		h.l.Records["operation"].Settled = false
		c := h.capability()
		cmd := capabilityport.CommandWrite{
			OperationID:  "operation",
			Handle:       p.handle,
			ConnectionID: "configured",
		}
		in, err := c.Write(cmd)
		if err != nil {
			t.Fatal(err)
		}
		drained := make(chan error, 1)
		go func() { drained <- c.DrainProcesses(t.Context()) }()
		synctest.Wait()
		if len(drained) != 0 || child.calls != 1 {
			t.Fatal("drain crossed pending input")
		}
		if _, err := c.StopOwned(t.Context(), stopParams(identity.ChatGPT, "operation")); commandfixture.FailureOf(t, err).Code != "PROCESS_UNAVAILABLE" || child.calls != 1 {
			t.Fatal("owner stopped during retirement", err)
		}
		if _, err := c.Write(cmd); commandfixture.FailureOf(t, err).Code != "PROCESS_UNAVAILABLE" {
			t.Fatal("another write entered during retirement", err)
		}
		h.l.WithGate(func(held repoport.LedgerHeld[*Attempt]) {
			held.Settle(repoport.SettleParams{
				ID:      "operation",
				Settled: true,
			})
			close(p.collectionDone)
		})
		synctest.Wait()
		if len(drained) != 0 {
			t.Fatal("collector completion crossed pending input")
		}
		in.End(capabilityport.CommandEndParams{
			Sent:   true,
			Known:  true,
			Closed: false,
		})
		if err := <-drained; err != nil || p.sequence != 1 {
			t.Fatal("drain lost the original input", err)
		}
	})
}

func TestDrainDuringWithdrawalWaitsForTheSameStop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, p, child := withdrawingChild(t)
		release := make(chan struct{})
		child.before = func() { <-release }
		local := rootOver(h, &rootRecords{view: h.l})
		global := h.capability()
		done := make(chan error, 2)
		go func() { done <- local.Withdraw(t.Context(), identity.ClaudeLocal) }()
		synctest.Wait()
		go func() { done <- global.DrainProcesses(t.Context()) }()
		synctest.Wait()
		close(release)
		synctest.Wait()
		if child.calls != 1 || len(done) != 0 || !h.l.State.Draining {
			t.Fatal("retirement repeated the request or skipped collection")
		}
		settleChild(h, p)
		for range 2 {
			if err := <-done; err != nil {
				t.Fatal(err)
			}
		}
		commandfixture.Unknown(t, global.Admit(identity.ClaudeLocal))
	})
}
