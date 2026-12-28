package session

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

func sealOf(id string) authority.Participant { return authority.Participant{ParticipantID: id} }

// The exact Close order: stop admission check, operation claim, negative
// authority before any shutdown IO, renewal detach and join, endpoint close,
// participant release, then disposition and the acknowledgement.
func TestCloseRunsItsStepsInOrder(t *testing.T) {
	h := newHarness(t)
	h.open("first")
	h.calls.take()
	out, err := h.close("close", nil)
	if err != nil || out.Recovery != "settled" {
		t.Fatal(out, err)
	}
	requireCalls(t, h.calls.take(), "stop restricted", "claim close", "guard close", "detach first", "renewal joined",
		"transport close", "owner release", "approval 1", "disposition first", "acknowledge settled")
	if h.service.current != nil || h.service.closedDigest != "digest-close" {
		t.Fatal("closed slot stayed current or lost its digest")
	}
	if r := h.service.retained; r == nil || r.Seal.ParticipantID != "participant-first" {
		t.Fatal("clean ordinary close did not retain its participant")
	}
}

func TestOriginalStopCloseValidatesItsParentAndConsumesTheParticipant(t *testing.T) {
	h := newHarness(t)
	h.open("first")
	h.calls.take()
	if _, err := h.close("close", func(c *CloseCommand) { c.OriginalStopParent = "parent" }); err != nil {
		t.Fatal(err)
	}
	requireCalls(t, h.calls.take(), "validate stop parent build backend runtime 7", "claim close", "guard close", "detach first",
		"renewal joined", "transport close", "owner withdraw stop parent", "approval 1", "disposition first", "acknowledge settled")
	if h.service.retained != nil || h.service.closedParentID != "parent" {
		t.Fatal("original stop retained its participant or lost its parent")
	}
}

// Missing stop capabilities refuse exactly as the failed store assertion did:
// before the claim and before any close step.
func TestCloseRefusesBeforeAnyEffect(t *testing.T) {
	for name, setup := range map[string]func(*harness, *CloseCommand){
		"no original stop validator": func(h *harness, c *CloseCommand) {
			h.service.originalStop = nil
			c.OriginalStopParent = "parent"
		},
		"original stop mismatch": func(h *harness, c *CloseCommand) {
			h.stop.validateErr = errors.New("other connector")
			c.OriginalStopParent = "parent"
		},
		"no stop restriction":  func(h *harness, _ *CloseCommand) { h.service.restriction = nil },
		"stop pending":         func(h *harness, _ *CloseCommand) { h.stop.restricted = true },
		"crossed binding":      func(_ *harness, c *CloseCommand) { c.Binding.RuntimeID = "other" },
		"no acknowledgement":   func(_ *harness, c *CloseCommand) { c.Acknowledge = nil },
		"claimed operation ID": func(h *harness, _ *CloseCommand) { h.root.claimErr = errors.New("claimed") },
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			slot := h.open("first")
			var cmd *CloseCommand
			_, err := h.close("close", func(c *CloseCommand) { setup(h, c); cmd = c })
			if err == nil {
				t.Fatal("close admitted")
			}
			if name == "claimed operation ID" {
				if !errors.Is(err, h.root.claimErr) {
					t.Fatal("claim refusal changed", err)
				}
			} else if !errors.Is(err, errUnavailable) {
				t.Fatal("refusal changed", err)
			}
			for _, call := range h.calls.take() {
				if call == "guard close" || call == "transport close" || call == "owner withdraw" || call == "owner release" || (call == "claim close" && name != "claimed operation ID") {
					t.Fatal("refused close had an effect", call, cmd.OperationID)
				}
			}
			if h.service.current != slot || slot.Closing() {
				t.Fatal("refused close changed the slot")
			}
		})
	}
}

func TestCloseWithoutASlotRefuses(t *testing.T) {
	h := newHarness(t)
	if _, err := h.close("close", nil); !errors.Is(err, errUnavailable) {
		t.Fatal(err)
	}
	if got := h.calls.take(); len(got) != 0 {
		t.Fatal(got)
	}
}

// The endpoint's files go once the close that was told nobody reads them has
// settled every handle; a failed close keeps them.
func TestACloseRetiresTheEndpointOnlyWhenItsClientIsGone(t *testing.T) {
	gone := func(cmd *CloseCommand) { cmd.ClientGone = true }
	for name, test := range map[string]struct {
		change func(*CloseCommand)
		fail   error
		want   int
	}{
		"gone":          {gone, nil, 1},
		"not proven":    {nil, nil, 0},
		"failed handle": {gone, errors.New("unsettled endpoint"), 0},
	} {
		h := newHarness(t)
		h.open("first")
		h.transport.closeErr = test.fail
		h.calls.take()
		_, err := h.close("close", test.change)
		if calls := h.calls.take(); !errors.Is(err, test.fail) || countOf(calls, "transport retire") != test.want {
			t.Fatal(name, err, calls)
		}
	}
}

// A failed close keeps the slot and its error; every later Close returns that
// memoized error after its own claim, with no second close IO.
func TestFailedCloseIsMemoizedWithoutSecondIO(t *testing.T) {
	h := newHarness(t)
	slot := h.open("first")
	h.transport.closeErr = errors.New("unsettled endpoint")
	h.calls.take()
	if _, err := h.close("close", nil); !errors.Is(err, h.transport.closeErr) {
		t.Fatal(err)
	}
	requireCalls(t, h.calls.take(), "stop restricted", "claim close", "guard close", "detach first", "renewal joined",
		"transport close", "owner withdraw")
	if h.service.current != slot || !slot.Closing() || h.service.retained != nil {
		t.Fatal("failed close dropped the slot or retained its participant")
	}
	h.transport.closeErr = nil
	if _, err := h.close("again", nil); err == nil || err.Error() != "unsettled endpoint" {
		t.Fatal("memoized error lost", err)
	}
	requireCalls(t, h.calls.take(), "stop restricted", "claim again")
	if _, err := h.service.Shutdown(context.Background(), ShutdownCommand{}); err == nil {
		t.Fatal("shutdown settled a failed slot")
	}
	requireCalls(t, h.calls.take())
}

// A failed withdrawal of an original Stop is the answer of that Close: nothing
// is acknowledged, the slot stays, and no later Close or Shutdown withdraws again
// or turns it into a success.
func TestAFailedOriginalStopIsNeverAcknowledged(t *testing.T) {
	h := newHarness(t)
	slot := h.open("first")
	lost := errors.New("store")
	h.owner.stopErr = lost
	h.calls.take()
	out, err := h.close("close", func(c *CloseCommand) { c.OriginalStopParent = "parent" })
	if out != nil || !errors.Is(err, lost) {
		t.Fatal(out, err)
	}
	requireCalls(t, h.calls.take(), "validate stop parent build backend runtime 7", "claim close", "guard close", "detach first",
		"renewal joined", "transport close", "owner withdraw stop parent")
	kept := func(step string) {
		t.Helper()
		if h.service.current != slot || !slot.Closing() || h.service.closed != nil || h.service.closedDigest != "" || h.service.retained != nil {
			t.Fatal(step, h.service.current, h.service.closed, h.service.closedDigest, h.service.retained)
		}
	}
	kept("close")
	h.owner.stopErr = nil
	if out, err := h.close("again", func(c *CloseCommand) { c.OriginalStopParent = "parent" }); out != nil || err == nil {
		t.Fatal("the second Close settled", out, err)
	}
	if _, err := h.service.Shutdown(context.Background(), ShutdownCommand{}); err == nil {
		t.Fatal("shutdown settled a failed original Stop")
	}
	for _, call := range h.calls.take() {
		if strings.HasPrefix(call, "owner ") || strings.HasPrefix(call, "acknowledge") || strings.HasPrefix(call, "withdraw retained") {
			t.Fatal("asked again", call)
		}
	}
	kept("later")
}

// A participant is retained only by a clean ordinary Close of a slot that knew
// it.
func TestOnlyACleanOrdinaryCloseRetainsTheParticipant(t *testing.T) {
	for name, test := range map[string]struct {
		setup  func(*harness, *CloseCommand)
		want   string
		retain bool
	}{
		"ordinary":        {func(*harness, *CloseCommand) {}, "owner release", true},
		"with a reason":   {func(_ *harness, c *CloseCommand) { c.Ordinary = false }, "owner withdraw", false},
		"release refused": {func(h *harness, _ *CloseCommand) { h.owner.releaseErr = errors.New("unconfirmed") }, "owner withdraw", false},
		"no participant":  {func(h *harness, _ *CloseCommand) { h.service.current.participant = nil }, "owner withdraw", false},
		"uncertain start": {func(h *harness, _ *CloseCommand) { h.service.current.startupUncertain = true }, "owner withdraw", false},
		"original stop fails": {func(h *harness, c *CloseCommand) {
			c.OriginalStopParent, h.owner.stopErr = "parent", errors.New("store")
		}, "owner withdraw stop parent", false},
		"original stop":      {func(_ *harness, c *CloseCommand) { c.OriginalStopParent = "parent" }, "owner withdraw stop parent", false},
		"endpoint unsettled": {func(h *harness, _ *CloseCommand) { h.transport.closeErr = errors.New("unsettled") }, "owner withdraw", false},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.open("first")
			h.calls.take()
			_, _ = h.close("close", func(c *CloseCommand) { test.setup(h, c) })
			calls := h.calls.take()
			found := false
			for _, call := range calls {
				found = found || call == test.want
				if (call == "owner withdraw" || call == "owner withdraw stop parent") && call != test.want {
					t.Fatal("unexpected participant step", call)
				}
			}
			if !found {
				t.Fatal("missing", test.want, calls)
			}
			if (h.service.retained != nil) != test.retain {
				t.Fatal("retained", h.service.retained)
			}
		})
	}
}

func TestOwnerStopCloseRecordsTheRetiredOwnerOnlyWhenConfirmed(t *testing.T) {
	for _, confirmed := range []bool{true, false} {
		h := newHarness(t)
		h.open("first")
		if !confirmed {
			h.owner.confirmErr = errors.New("presentation refused")
		}
		if _, err := h.close("close", func(c *CloseCommand) { c.Ordinary, c.OwnerStop = false, true }); err != nil {
			t.Fatal(err)
		}
		closed := h.service.closed
		if closed == nil || closed.OwnerStopped != confirmed || closed.Retired != confirmed || closed.Attachment.name != "first" ||
			closed.OwnerID != "owner" || closed.ComputerID != "computer" || closed.Binding != h.binding {
			t.Fatal("closed origin", confirmed, closed)
		}
	}
}

// An acknowledgement that cannot be encoded refuses the reply; the closed
// slot stays closed and its origin is kept, but no digest can verify it.
func TestCloseWithAFailedAcknowledgementKeepsTheClosureWithoutADigest(t *testing.T) {
	h := newHarness(t)
	h.open("first")
	_, err := h.close("close", func(c *CloseCommand) {
		c.OriginalStopParent = "parent"
		c.Acknowledge = func(string) (string, error) { return "", errors.New("encode") }
	})
	if !errors.Is(err, errUnavailable) || h.service.current != nil || h.service.closed == nil || h.service.closedDigest != "" {
		t.Fatal("failed acknowledgement", err)
	}
	q := VerifyOriginalCloseQuery{ParentID: "parent", OperationID: "close", ReceiptDigest: "digest-close", BackendGeneration: "backend", RuntimeID: "runtime"}
	if _, err := h.service.VerifyOriginalClose(context.Background(), q); !errors.Is(err, errUnavailable) {
		t.Fatal("verified an unacknowledged Close", err)
	}
}

// A Close whose context ends while it waits for the renewal join reports
// that context error, still closes the endpoint and withdraws, and keeps the
// slot with its memoized error.
func TestCloseReportsAnUnjoinedRenewal(t *testing.T) {
	h := newHarness(t)
	release := make(chan struct{})
	slot := h.started("stuck", func(context.Context) { <-release })
	slot.participant = nil
	t.Cleanup(func() { close(release) })
	h.calls.take()
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	_, err := h.service.Close(ctx, CloseCommand{OperationID: "close", Binding: h.binding, Ordinary: true,
		Acknowledge: func(string) (string, error) { return "", nil }})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("unjoined renewal not reported", err)
	}
	requireCalls(t, h.calls.take(), "stop restricted", "claim close", "guard close", "detach stuck", "transport close", "owner withdraw")
	if h.service.current != slot || !slot.Closing() {
		t.Fatal("unsettled close dropped the slot")
	}
}

func TestCloseJoinsTheRenewal(t *testing.T) {
	h := newHarness(t)
	h.open("first")
	cancel, done := h.renewal()
	if cancel == nil || done == nil {
		t.Fatal("renewal not started")
	}
	select {
	case <-done:
		t.Fatal("renewal ended before Close")
	default:
	}
	if _, err := h.close("close", nil); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	default:
		t.Fatal("Close returned before the renewal join")
	}
}

// Each Close keeps an origin with a sequence of its own, which is what lets a
// later recheck tell the origin it read from a successor.
func TestCloseGivesEachKeptOriginItsOwnSequence(t *testing.T) {
	h := newHarness(t)
	h.open("first")
	if _, err := h.close("first-close", nil); err != nil {
		t.Fatal(err)
	}
	first := h.service.closed.sequence
	h.open("second")
	if _, err := h.close("second-close", nil); err != nil {
		t.Fatal(err)
	}
	if second := h.service.closed.sequence; second == first {
		t.Fatal("a later Close kept the earlier origin's identity", second)
	}
}

// A journal that cannot be read holds no ordinary Close: closing only takes
// away.
func TestAnUnreadStopStatusHoldsNoClose(t *testing.T) {
	h := newHarness(t)
	h.open("first")
	h.stop.restricted, h.stop.statusErr = true, errors.New("unreadable")
	if _, err := h.close("close", nil); err != nil || h.service.current != nil {
		t.Fatal(err)
	}
}

// Settle lets go of a slot whose Open or Close ended unknown only where the
// journal reads no live participant of it and no handler of its endpoint lives.
// A Close is never asked twice. A participant which is still read is revoked: a
// live read says that nothing has revoked it. The endpoint's files go where the
// caller says nobody reads them.
func TestSettleLetsGoOnlyWhereNoParticipantIsLive(t *testing.T) {
	lost := errors.New("lost")
	unpublished := func(t *testing.T, h *harness) {
		h.ports.participant.publishErr = lost
		if _, err := h.openWith(h.openCommand("open")); err == nil {
			t.Fatal("a lost publication was told as opened")
		}
	}
	unclosed := func(t *testing.T, h *harness) {
		h.transport.closeErr = lost
		h.open("first")
		if _, err := h.close("close", nil); err == nil {
			t.Fatal("a lost close was told as closed")
		}
	}
	for name, test := range map[string]struct {
		break_ func(*testing.T, *harness)
		settle func(*harness)
		holds  bool
		// revocations Settle asks, endpoints whose files it removes, and the
		// revocations another Settle asks.
		revoked, retired, again int
	}{
		"a lost publication":           {unpublished, func(*harness) {}, false, 0, 0, 0},
		"a Close that was never asked": {func(_ *testing.T, h *harness) { h.open("first") }, func(*harness) {}, false, 0, 1, 0},
		"a handler that has ended":     {unclosed, func(h *harness) { h.transport.closeErr = nil }, false, 0, 1, 0},
		"a handler that still lives":   {unclosed, func(*harness) {}, true, 0, 0, 0},
		"a revocation the Close never wrote": {unclosed, func(h *harness) {
			h.transport.closeErr, h.ports.live = nil, &authority.Participant{}
			h.root.onWithdraw = func() { h.ports.live = nil }
		}, false, 1, 1, 0},
		"a revocation that commits and is not read back": {unclosed, func(h *harness) {
			h.transport.closeErr, h.ports.live, h.root.withdrawErr = nil, &authority.Participant{}, lost
			h.root.onWithdraw = func() { h.ports.live = nil }
		}, false, 1, 1, 0},
		"a revocation that is not read back": {unpublished, func(h *harness) {
			h.ports.live = &authority.Participant{}
			h.root.onWithdraw = func() { h.ports.snapshotErr = lost }
		}, true, 1, 0, 0},
		"a participant that stays live": {unpublished, func(h *harness) { h.ports.live = &authority.Participant{} }, true, 1, 0, 1},
		"an unreadable journal":         {unpublished, func(h *harness) { h.ports.snapshotErr = lost }, true, 0, 0, 0},
		"a pending original Stop":       {unpublished, func(h *harness) { h.stop.restricted = true }, true, 0, 0, 0},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			test.break_(t, h)
			h.calls.take()
			test.settle(h)
			out, err := h.service.Settle(context.Background(), SettleCommand{ClientGone: true})
			log := h.calls.take()
			if (err != nil) != test.holds || (out == nil) != test.holds || (h.service.current != nil) != test.holds {
				t.Fatal(out, err, log)
			}
			revoked := func(log []string) (n int) {
				for _, entry := range log {
					if strings.HasPrefix(entry, "withdraw retained ") {
						n++
					}
				}
				return n
			}
			if revoked(log) != test.revoked || countOf(log, "transport retire") != test.retired {
				t.Fatal(log)
			}
			_, _ = h.service.Settle(context.Background(), SettleCommand{})
			if again := h.calls.take(); revoked(again) != test.again || countOf(again, "owner withdraw") != 0 || countOf(again, "transport retire") != 0 {
				t.Fatal("another Settle", again)
			}
		})
	}
}

// A renewal which outlives the Close keeps the slot as a handler does, whatever
// the journal reads.
func TestSettleAwaitsTheRenewalOfAnUnfinishedClose(t *testing.T) {
	h := newHarness(t)
	release := make(chan struct{})
	slot := h.started("stuck", func(context.Context) { <-release })
	slot.participant = nil
	bounded := func() (context.Context, context.CancelFunc) {
		return context.WithTimeout(context.Background(), 200*time.Millisecond)
	}
	ctx, cancel := bounded()
	defer cancel()
	if _, err := h.service.Close(ctx, CloseCommand{OperationID: "close", Binding: h.binding, Ordinary: true,
		Acknowledge: func(string) (string, error) { return "", nil }}); err == nil {
		t.Fatal("an unjoined renewal was told as closed")
	}
	again, stop := bounded()
	defer stop()
	if _, err := h.service.Settle(again, SettleCommand{}); !errors.Is(err, context.DeadlineExceeded) || h.service.current != slot {
		t.Fatal("let go of a slot whose renewal lives", err)
	}
	close(release)
	if _, err := h.service.Settle(context.Background(), SettleCommand{}); err != nil || h.service.current != nil {
		t.Fatal(err)
	}
}

// The endpoint of a failed start has no listener: its Close can only fail, and
// it has no handler to await.
func TestSettleLetsGoOfAFailedEndpointStart(t *testing.T) {
	lost := errors.New("lost")
	h := newHarness(t)
	h.ports.startErr, h.ports.closeErr, h.ports.endpoint = lost, lost, &connector.Endpoint{}
	if _, err := h.openWith(h.openCommand("open")); err == nil {
		t.Fatal("a failed start was told as opened")
	}
	if _, err := h.service.Settle(context.Background(), SettleCommand{ClientGone: true}); err != nil || h.service.current != nil {
		t.Fatal(err, h.calls.take())
	}
}

// A wait which used up the caller's bound does not cost the revocation: it has
// a short bound of its own, which ends one that does not come back.
func TestSettleRevokesUnderABoundOfItsOwn(t *testing.T) {
	lost := errors.New("lost")
	unfinished := func(t *testing.T) (*harness, context.Context) {
		h := newHarness(t)
		h.transport.closeErr = lost
		h.open("first")
		if _, err := h.close("close", nil); err == nil {
			t.Fatal("a lost close was told as closed")
		}
		h.transport.closeErr, h.ports.live = nil, &authority.Participant{}
		h.root.onWithdraw = func() { h.ports.live = nil }
		ctx, cancel := context.WithCancel(context.Background())
		h.transport.onClose = cancel
		return h, ctx
	}

	h, ctx := unfinished(t)
	if _, err := h.service.Settle(ctx, SettleCommand{}); err != nil || h.service.current != nil {
		t.Fatal(err, h.calls.take())
	}

	h, ctx = unfinished(t)
	h.root.hangs = true
	before := len(h.ports.timers.Durations())
	settled := make(chan error, 1)
	go func() {
		_, err := h.service.Settle(ctx, SettleCommand{})
		settled <- err
	}()
	for deadline := time.Now().Add(5 * time.Second); !h.ports.timers.Fire(before, time.UnixMilli(1)); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the revocation has no bound")
		}
	}
	select {
	case err := <-settled:
		if err == nil || h.service.current == nil || h.ports.timers.Durations()[before] != 3*time.Second {
			t.Fatal(err, h.ports.timers.Durations())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the bound did not end the revocation")
	}
}

// The origin names the ledger the home held when the Close was asked: one
// composed while it waits for the admission is never asked for its recovery.
func TestCloseNamesTheLedgerHeldBeforeItWaits(t *testing.T) {
	h := newHarness(t)
	h.open("first")
	asked := h.ports.ledger
	h.admission.Hold()
	var out *CloseResult
	done := make(chan error, 1)
	go func() {
		var err error
		out, err = h.close("close", nil)
		done <- err
	}()
	bound, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	if err := h.admission.AwaitWaiting(bound, 1); err != nil {
		t.Fatal("the Close did not wait for the held admission", err)
	}
	h.ports.ledger = &ledgerDouble{p: h.ports, disposition: ledger.SettledLedger}
	h.admission.Release()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if h.service.closed.Ledger != repo.ConnectorLedger(asked) || out.Recovery != string(ledger.Unavailable) {
		t.Fatal("the origin names a ledger composed during the wait", out.Recovery)
	}
}
