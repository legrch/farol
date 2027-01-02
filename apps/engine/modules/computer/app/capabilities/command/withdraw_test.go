package command

import (
	"context"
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

func claudeAttempt(h *harness, id string) capabilityport.CommandAttempt {
	cmd := attempted(h, id)
	slot := &commandfixture.Slot{Served: h.slot.Served}
	slot.Served.Client = identity.ClaudeLocal
	cmd.Owner = slot
	return cmd
}

func TestWithdrawClosesBeforeClaimAndCancelsPreparation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		c := h.capability()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		cmd := claudeAttempt(h, "preparing")
		cmd.End = cancel
		start, err := c.Begin(ctx, cmd)
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- c.Withdraw(t.Context(), identity.ClaudeLocal) }()
		synctest.Wait()
		if ctx.Err() == nil || len(done) != 0 {
			t.Fatal("withdrawal crossed preparation")
		}
		_, err = c.Begin(t.Context(), claudeAttempt(h, "later"))
		commandfixture.Unknown(t, err)
		if len(h.l.Claims) != 1 || h.l.Records["later"] != nil {
			t.Fatal("closed admission reserved another operation")
		}
		_, err = start.Run(t.Context(), capabilityport.RunParams{Process: h.owned.S})
		if commandfixture.FailureOf(t, err).Code != "PROCESS_UNAVAILABLE" || h.owned.R.Calls != 0 || h.owned.Launch.Calls != 0 {
			t.Fatal("a prepared command crossed withdrawal", err)
		}
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	})
}

// The fixture engine has a fixed client and operation. Give its in-memory
// completion the scope of the test admission.
type scopedEngine struct {
	capabilityport.Process
	scope process.ConnectorScope
	id    string
}

func (e scopedEngine) Capture(ctx context.Context) (*process.Completion, error) {
	out, err := e.Process.Capture(ctx)
	if err == nil {
		out.Scope = e.scope
		out.Intent.OperationID = e.id
	}
	return out, err
}

func commandEngine(t *testing.T, start capabilityport.StartingAttempt, cmd capabilityport.CommandAttempt, job commandfixture.Owned) capabilityport.Process {
	t.Helper()
	scope := commandfixture.Scope()
	scope.Host = cmd.Owner.Host()
	scope.ConnectionID = scope.Host.ConnectionID()
	if _, err := start.Originate(scope); err != nil {
		t.Fatal(err)
	}
	return scopedEngine{
		Process: job.S,
		scope:   scope,
		id:      cmd.OperationID,
	}
}

func TestWithdrawWaitsForLateChildAndPublication(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		publisher := &commandfixture.Publisher{
			Journal: commandfixture.Journal{Reservation: h.owned.R},
			Digest:  strings.Repeat("a", 64),
			L:       &h.l.Held,
		}
		h.journal = publisher
		c := h.capability()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		cmd := claudeAttempt(h, "operation")
		cmd.End = cancel
		start, err := c.Begin(ctx, cmd)
		if err != nil {
			t.Fatal(err)
		}
		engine := commandEngine(t, start, cmd, h.owned)
		spawning := make(chan struct{})
		h.owned.Launch.After = func() {
			close(spawning)
			<-ctx.Done()
		}
		exit := make(chan struct{})
		h.owned.Child.Wait = func(context.Context) error {
			<-exit
			return nil
		}
		result := make(chan error, 1)
		go func() {
			_, err := start.Run(ctx, capabilityport.RunParams{Process: engine})
			result <- err
		}()
		<-spawning
		done := make(chan error, 1)
		go func() { done <- c.Withdraw(t.Context(), identity.ClaudeLocal) }()
		synctest.Wait()
		if ctx.Err() == nil {
			cancel()
			close(exit)
			t.Fatal("withdrawal missed dispatch in progress")
		}
		commandfixture.Unknown(t, <-result)
		synctest.Wait()
		if len(done) != 0 || h.owned.Child.Cancels != 1 || publisher.Publishes != 0 {
			t.Fatal("withdrawal missed the late child or returned before collection")
		}
		close(exit)
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if publisher.Publishes != 1 || h.owned.Child.Waits.Load() != 1 || !h.l.Records["operation"].Settled {
			t.Fatal("the late child's result was not collected once")
		}
	})
}

func withdrawingChild(t *testing.T) (*harness, *Attempt, *stopChild) {
	t.Helper()
	h := newHarness(t)
	child := &stopChild{answer: process.CancelStatusRequested}
	p := staged{
		Owner:          claudeAttempt(h, "claude").Owner,
		Service:        child,
		CollectionDone: make(chan struct{}),
	}.Attempt()
	h.stage("claude", p, false)
	return h, p, child
}

func settleChild(h *harness, p *Attempt) {
	h.l.WithGate(func(held repoport.LedgerHeld[*Attempt]) {
		held.Settle(repoport.SettleParams{
			ID:      "claude",
			Settled: true,
		})
		close(p.collectionDone)
	})
}

func TestWithdrawSharesOneStopWhileChatGPTKeepsRunning(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, p, child := withdrawingChild(t)
		first := commandfixture.NewOwned(t, nil, nil, false)
		exit := make(chan struct{})
		first.Child.Wait = func(context.Context) error {
			<-exit
			return nil
		}
		h.journal = &commandfixture.Publisher{
			Journal: commandfixture.Journal{Reservation: h.owned.R},
			Digest:  strings.Repeat("d", 64),
			L:       &h.l.Held,
		}
		c := h.capability()
		run := func(id string, job commandfixture.Owned) <-chan struct{} {
			t.Helper()
			cmd := attempted(h, id)
			start, err := c.Begin(t.Context(), cmd)
			if err != nil {
				t.Fatal(err)
			}
			engine := commandEngine(t, start, cmd, job)
			if _, err := start.Run(t.Context(), capabilityport.RunParams{Process: engine}); err != nil {
				t.Fatal(err)
			}
			return h.l.Records[id].Attempt.CollectionDone()
		}
		running := run("first", first)
		release := make(chan struct{})
		child.before = func() { <-release }
		done := make(chan error, 2)
		for range 2 {
			other := rootOver(h, &rootRecords{view: h.l})
			go func() { done <- other.Withdraw(t.Context(), identity.ClaudeLocal) }()
		}
		synctest.Wait()
		<-run("operation", h.owned)
		synctest.Wait()
		if len(done) != 0 || child.calls != 1 || first.Child.Cancels != 0 || h.owned.Child.Cancels != 0 || !h.l.Records["operation"].Settled {
			t.Fatal("a stop was repeated or crossed clients")
		}
		close(release)
		synctest.Wait()
		if len(done) != 0 || c.Admit(identity.ClaudeLocal) == nil {
			t.Fatal("a stop receipt alone reopened admission")
		}
		settleChild(h, p)
		for range 2 {
			if err := <-done; err != nil {
				t.Fatal(err)
			}
		}
		select {
		case <-running:
			t.Fatal("the first ChatGPT command ended during withdrawal")
		default:
		}
		close(exit)
		<-running
		synctest.Wait()
		if first.Child.Cancels != 0 || !h.l.Records["first"].Settled || !h.l.State.DrainingClaudeLocal || h.l.State.DrainingChatGPT {
			t.Fatal("the other client lost its command or admission")
		}
	})
}

func TestWithdrawKeepsAnUnknownStopForRetirement(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, p, child := withdrawingChild(t)
		child.answer = process.CancelStatusUnknown
		c := h.capability()
		done := make(chan error, 1)
		go func() { done <- c.Withdraw(t.Context(), identity.ClaudeLocal) }()
		synctest.Wait()
		close(p.collectionDone)
		commandfixture.Unknown(t, <-done)
		commandfixture.Unknown(t, c.Withdraw(t.Context(), identity.ClaudeLocal))
		commandfixture.Unknown(t, c.Admit(identity.ClaudeLocal))
		if !p.cancelUnknown || child.calls != 1 || h.l.State.Frozen || h.l.State.Retired != nil || h.l.State.Draining {
			t.Fatal("withdrawal lost the unknown stop or retired the ledger")
		}
		if err := c.DrainProcesses(t.Context()); !reflect.DeepEqual(err, mutation.ProcessRetirement()) {
			t.Fatal("retirement hid the uncertainty", err)
		}
		if !h.l.State.Frozen || h.l.State.Retired == nil || child.calls != 1 {
			t.Fatal("retirement lost the earlier uncertainty or repeated the stop")
		}
	})
}

func TestWithdrawDeadlineRequiresFreshConfirmation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, p, child := withdrawingChild(t)
		c := h.capability()
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		commandfixture.Unknown(t, c.Withdraw(ctx, identity.ClaudeLocal))
		if ctx.Err() != context.DeadlineExceeded || child.calls != 1 || !h.l.State.DrainingClaudeLocal || h.l.State.Frozen {
			t.Fatal("deadline lost the client fence or retired the ledger")
		}
		settleChild(h, p)
		commandfixture.Unknown(t, c.Admit(identity.ClaudeLocal))
		if err := c.Withdraw(t.Context(), identity.ClaudeLocal); err != nil || child.calls != 1 {
			t.Fatal("a fresh check repeated a stop or missed settlement", err)
		}
		if err := c.Admit(identity.ClaudeLocal); err != nil {
			t.Fatal(err)
		}
	})
}

// heldChild neither stops nor ends until its callers give up.
type heldChild struct {
	stopChild
}

func (c *heldChild) Stop(ctx context.Context, _ string) (process.CancelStatus, error) {
	c.calls++
	<-ctx.Done()
	return "", ctx.Err()
}

func (c *heldChild) Wait(ctx context.Context) error {
	<-ctx.Done()
	return ctx.Err()
}

// A close withdraws under a bound, ends the lifetime and withdraws again without
// one. A command that does not stop holds neither of them.
func TestWithdrawAfterTheLifetimeDoesNotWaitForACommandThatDoesNotStop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		lifetime, end := context.WithCancel(t.Context())
		defer end()
		h.d.Lifetime = lifetime
		child := &heldChild{}
		p := staged{
			Owner:          claudeAttempt(h, "claude").Owner,
			Service:        child,
			CollectionDone: make(chan struct{}),
		}.Attempt()
		h.stage("claude", p, false)
		go h.call().collect(p, child, "claude")

		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		c := h.capability()
		commandfixture.Unknown(t, c.Withdraw(ctx, identity.ClaudeLocal))
		end()
		commandfixture.Unknown(t, c.Withdraw(context.Background(), identity.ClaudeLocal))
		if child.calls != 1 || h.l.Records["claude"].Settled {
			t.Fatal("the stop was repeated or its unknown end was settled")
		}
	})
}
