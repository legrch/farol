package session

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func TestSettleKeepsPublicationWaitingUntilWithdrawalIsReadBack(t *testing.T) {
	h := newHarness(t)
	slot := h.open("first")
	slot.participantID = slot.participant.Seal.ParticipantID
	h.transport.closeErr = errors.New("lost close")
	if _, err := h.close("close", nil); err == nil {
		t.Fatal("expected an unfinished close")
	}
	h.transport.closeErr = nil
	h.ports.live = &slot.participant.Seal
	gate := &publicationGate{waiting: make(chan struct{}, 1), calls: h.calls}
	h.service.gate = gate
	committed := make(chan struct{})
	readBack := make(chan struct{})
	resume := sync.OnceFunc(func() { close(readBack) })
	defer resume()
	h.root.onWithdraw = func() {
		h.ports.live = nil
		close(committed)
		<-readBack
	}
	h.calls.take()
	settled := make(chan error, 1)
	go func() {
		settled <- h.service.Settle(context.Background(), false)
	}()
	select {
	case <-committed:
	case <-time.After(wait):
		t.Fatal("withdrawal did not commit")
	}
	published := make(chan error, 1)
	go func() {
		published <- gate.HoldPublication(func() error {
			h.calls.add("published")
			return nil
		})
	}()
	select {
	case <-gate.waiting:
		resume()
	case <-published:
		t.Fatal("publication entered before withdrawal readback")
	case <-time.After(wait):
		t.Fatal("publication did not reach the gate")
	}
	select {
	case err := <-settled:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(wait):
		t.Fatal("withdrawal did not finish")
	}
	select {
	case err := <-published:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(wait):
		t.Fatal("publication stayed blocked after readback")
	}
	snapshot := "snapshot " + slot.participantID
	requireCalls(t, h.calls.take(), "stop restricted", "transport close", "gate", snapshot,
		"withdraw retained "+slot.participantID, snapshot, "gate free", "gate", "published", "gate free")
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
			err := h.service.Settle(context.Background(), true)
			log := h.calls.take()
			if (err != nil) != test.holds || (h.service.current != nil) != test.holds {
				t.Fatal(err, log)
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
			_ = h.service.Settle(context.Background(), false)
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
	if _, err := h.service.Close(ctx, connector.CloseCommand{OperationID: "close", Binding: h.binding, Ordinary: true}, func(string) (string, error) { return "", nil }); err == nil {
		t.Fatal("an unjoined renewal was told as closed")
	}
	again, stop := bounded()
	defer stop()
	if err := h.service.Settle(again, false); !errors.Is(err, context.DeadlineExceeded) || h.service.current != slot {
		t.Fatal("let go of a slot whose renewal lives", err)
	}
	close(release)
	if err := h.service.Settle(context.Background(), false); err != nil || h.service.current != nil {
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
	if err := h.service.Settle(context.Background(), true); err != nil || h.service.current != nil {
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
	if err := h.service.Settle(ctx, false); err != nil || h.service.current != nil {
		t.Fatal(err, h.calls.take())
	}

	h, ctx = unfinished(t)
	h.root.hangs = true
	before := len(h.ports.timers.Durations())
	settled := make(chan error, 1)
	go func() {
		err := h.service.Settle(ctx, false)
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
