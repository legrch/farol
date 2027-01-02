package command

import (
	"context"
	"testing"
	"testing/synctest"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	"github.com/legrch/farol/tests/support/commandfixture"
)

type stopChild struct {
	capabilityport.Process
	calls   int
	answer  process.CancelStatus
	failure error
	before  func()
}

func (s *stopChild) Handle() string { return "original" }

func (s *stopChild) Stop(_ context.Context, handle string) (process.CancelStatus, error) {
	if handle != "original" {
		panic("wrong child")
	}
	s.calls++
	if s.before != nil {
		s.before()
	}
	return s.answer, s.failure
}

func stopFixture(t *testing.T) (*harness, *Attempt, *stopChild) {
	h := newHarness(t)
	p := ownerAttempt(h)
	child := &stopChild{answer: process.CancelStatusRequested}
	p.service = child
	h.stage("operation", p, true)
	return h, p, child
}

func stopParams(client identity.Client, id string) capabilityport.StopOwnedParams {
	return capabilityport.StopOwnedParams{
		Client:      client,
		OperationID: id,
	}
}

func TestStopOwnedWaitsForOneSignal(t *testing.T) {
	for _, first := range []string{"owner", "connector", "drain"} {
		t.Run(first, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h, p, child := stopFixture(t)
				service := h.capability()
				release := make(chan struct{})
				child.before = func() { <-release }
				go func() {
					switch first {
					case "owner":
						if _, err := service.StopOwned(t.Context(), stopParams(identity.ChatGPT, "operation")); err != nil {
							t.Error(err)
						}
					case "connector":
						claim, err := h.capability().Control(capabilityport.ControlParams{
							Operation: "operation",
							Handle:    child.Handle(),
							Slot:      h.slot,
						})
						if err != nil {
							t.Error(err)
							return
						}
						_, err = claim.Stop(t.Context(), child.Handle())
						claim.End(err != nil)
					case "drain":
						h.c.stopForDrain(t.Context(), p)
					}
				}()
				synctest.Wait()
				if !p.cancelling || child.calls != 1 || first != "drain" && h.l.Records["operation"].Settled {
					t.Fatal("stop was not claimed")
				}
				done := make(chan struct{})
				go func() {
					defer close(done)
					if ended, err := service.StopOwned(t.Context(), stopParams(identity.ChatGPT, "operation")); err != nil || ended {
						t.Error(ended, err)
					}
				}()
				synctest.Wait()
				select {
				case <-done:
					t.Fatal("second press bypassed the claim")
				default:
				}
				close(release)
				synctest.Wait()
				<-done
				if ended, err := service.StopOwned(t.Context(), stopParams(identity.ChatGPT, "operation")); ended || err != nil || child.calls != 1 || !p.stopRequested || !h.l.Records["operation"].Settled {
					t.Fatal("repeated stop", ended, err, child.calls)
				}
			})
		})
	}
}

func TestStopOwnedKeepsUnknownAndReleasesARefusal(t *testing.T) {
	for _, mode := range []string{"lost", "unknown", "timeout", "refused"} {
		t.Run(mode, func(t *testing.T) {
			h, p, child := stopFixture(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			switch mode {
			case "lost":
				child.failure = uncertain()
			case "unknown":
				child.answer = process.CancelStatusUnknown
			case "timeout":
				child.before = cancel
			case "refused":
				child.failure = refuse("PROCESS_HANDLE_MISMATCH")
			}
			service := h.capability()
			_, err := service.StopOwned(ctx, stopParams(identity.ChatGPT, "operation"))
			if mode == "refused" {
				if commandfixture.FailureOf(t, err).Code != "PROCESS_HANDLE_MISMATCH" || p.stopRequested || p.cancelUnknown {
					t.Fatal(err)
				}
				child.failure = nil
				if _, err = service.StopOwned(t.Context(), stopParams(identity.ChatGPT, "operation")); err != nil || child.calls != 2 {
					t.Fatal("refusal consumed a stop", err)
				}
				return
			}
			commandfixture.Unknown(t, err)
			_, err = service.StopOwned(t.Context(), stopParams(identity.ChatGPT, "operation"))
			commandfixture.Unknown(t, err)
			if child.calls != 1 || !p.cancelUnknown || h.l.Records["operation"].Settled {
				t.Fatal("unknown was retried or settled")
			}
		})
	}
}

func TestStopOwnedSendsNothingDuringCompletionOrRetirement(t *testing.T) {
	h, p, child := stopFixture(t)
	service := h.capability()
	p.execution.Result = &process.Completion{}
	if ended, err := service.StopOwned(t.Context(), stopParams(identity.ChatGPT, "operation")); !ended || err != nil {
		t.Fatal(ended, err)
	}
	p.execution.Result = nil
	h.l.State.Reserved = identity.ChatGPT
	rows, err := service.Owned()
	if err != nil || len(rows) != 1 || rows[0].CanStop {
		t.Fatal(rows, err)
	}
	for _, id := range []string{"operation", "absent"} {
		_, err := service.StopOwned(t.Context(), stopParams(identity.ChatGPT, id))
		if commandfixture.FailureOf(t, err).Code != "PROCESS_UNAVAILABLE" || child.calls != 0 {
			t.Fatal(id, err)
		}
	}
}

// An end that is still being read is no proof. The press waits for it, sends
// nothing and answers what the reading found.
func TestStopOwnedWaitsForTheEndBeingRead(t *testing.T) {
	for _, mode := range []string{"validated", "released", "refused", "timeout"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h, p, child := stopFixture(t)
				client := identity.ChatGPT
				if mode == "released" || mode == "validated" {
					client = identity.ClaudeLocal
					p.full = false
					p.client = client
					p.execution.Origin.Host.Client = client
				}
				service := h.capability()
				p.capturing, p.collectionDone = true, make(chan struct{})
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				var ended bool
				var err error
				done := make(chan struct{})
				go func() {
					defer close(done)
					ended, err = service.StopOwned(ctx, stopParams(client, "operation"))
				}()
				synctest.Wait()
				select {
				case <-done:
					t.Fatal("answered before the end was read", ended, err)
				default:
				}
				switch mode {
				case "validated":
					p.execution.Result = &process.Completion{}
				case "released":
					p.execution.Result = &process.Completion{}
					delete(h.l.Records, "operation")
				case "refused":
					p.collectionErr = uncertain()
				case "timeout":
					cancel()
				}
				if mode != "timeout" {
					p.capturing = false
					close(p.collectionDone)
				}
				<-done
				if child.calls != 0 {
					t.Fatal("a signal was sent")
				}
				if mode == "validated" || mode == "released" {
					if !ended || err != nil {
						t.Fatal(ended, err)
					}
					return
				}
				if ended {
					t.Fatal("an unproven end was reported")
				}
				commandfixture.Unknown(t, err)
			})
		})
	}
}

// The child's own answer that it has already ended is the same for every press.
func TestStopOwnedLeavesAnAlreadyTerminalAnswerToTheCollector(t *testing.T) {
	h, _, child := stopFixture(t)
	child.answer = process.CancelStatusAlreadyTerminal
	for range 2 {
		if ended, err := h.capability().StopOwned(t.Context(), stopParams(identity.ChatGPT, "operation")); ended || err != nil {
			t.Fatal(ended, err)
		}
	}
	if child.calls != 1 {
		t.Fatal(child.calls)
	}
}

func TestOwnerListsAndStopsBothClients(t *testing.T) {
	for _, owner := range []identity.Client{identity.ChatGPT, identity.ClaudeLocal} {
		h, p, child := stopFixture(t)
		p.client = owner
		p.execution.Origin.Host.Client = owner
		p.execution.Origin.ConnectionID = p.execution.Origin.Host.ConnectionID()
		c := h.capability()
		other := identity.ClaudeLocal
		if owner == identity.ClaudeLocal {
			other = identity.ChatGPT
			p.full = false
		}
		if _, err := c.StopOwned(t.Context(), stopParams(other, "operation")); err == nil || child.calls != 0 {
			t.Fatal("crossed stop", owner, err)
		}
		if rows, err := c.Owned(); err != nil || len(rows) != 1 || rows[0].Client != owner || !rows[0].CanStop {
			t.Fatal("owner lost command", owner, rows, err)
		}
		if _, err := c.StopOwned(t.Context(), stopParams(owner, "operation")); err != nil || child.calls != 1 {
			t.Fatal("owner could not stop command", owner, err)
		}
	}
}

func TestRecoveryBlocksOnlyItsOwnCommands(t *testing.T) {
	h, p, child := stopFixture(t)
	other := ownerAttempt(h)
	other.client = identity.ClaudeLocal
	other.execution.Origin.Host.Client = identity.ClaudeLocal
	h.stage("other", other, true)
	h.l.State.Reserved = identity.ClaudeLocal
	c := h.capability()
	rows, err := c.Owned()
	if err != nil || len(rows) != 2 {
		t.Fatal(rows, err)
	}
	for _, row := range rows {
		if row.CanStop != (row.OperationID == "operation") {
			t.Error("wrong stop permission", row)
		}
	}
	if _, err := c.StopOwned(t.Context(), stopParams(identity.ClaudeLocal, "other")); err == nil {
		t.Fatal("stopped the reserved command")
	}
	if _, err := c.StopOwned(t.Context(), stopParams(identity.ChatGPT, "operation")); err != nil || child.calls != 1 || !p.stopRequested {
		t.Fatal("foreign reservation blocked the original child", err)
	}
}

func TestLocalOwnerJoinsWithdrawalAndKeepsUnknown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, p, child := stopFixture(t)
		p.client = identity.ClaudeLocal
		p.execution.Origin.Host.Client = p.client
		p.full = false
		p.owner = nil
		h.l.State.DrainingClaudeLocal = true
		child.answer = process.CancelStatusUnknown
		release := make(chan struct{})
		child.before = func() { <-release }
		go h.c.stopForDrain(t.Context(), p)
		synctest.Wait()
		local := h.capability()
		done := make(chan error, 1)
		go func() {
			_, err := local.StopOwned(t.Context(), stopParams(identity.ClaudeLocal, "operation"))
			done <- err
		}()
		synctest.Wait()
		if len(done) != 0 || child.calls != 1 {
			t.Fatal("press bypassed the withdrawal claim")
		}
		close(release)
		commandfixture.Unknown(t, <-done)
		_, err := local.StopOwned(t.Context(), stopParams(identity.ClaudeLocal, "operation"))
		commandfixture.Unknown(t, err)
		if child.calls != 1 {
			t.Fatal("lost answer led to another signal")
		}
	})
}
