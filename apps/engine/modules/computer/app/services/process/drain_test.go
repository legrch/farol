package process

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

func TestDrainFencesUnsettledProcessesOnce(t *testing.T) {
	retired := errors.New("retired")
	h := newConnectorHarness(t)
	h.d.Retirement = func() error { return retired }
	c := NewConnector(h.d)
	done := make(chan struct{})
	close(done)
	h.stage("settled", Fixture{CollectionDone: done}.Attempt(), true)
	if _, err := c.Drain(context.Background(), DrainCommand{}); err != nil || !h.l.state.Draining || h.l.state.Frozen {
		t.Fatal("settled processes did not drain", err)
	}
	h.stage("unsettled", Fixture{CollectionDone: done}.Attempt(), false)
	if _, err := c.Drain(context.Background(), DrainCommand{}); !errors.Is(err, retired) || !h.l.state.Frozen {
		t.Fatal("unsettled process passed retirement", err)
	}
	h.l.state.Retired = errors.New("earlier")
	if _, err := c.Drain(context.Background(), DrainCommand{}); err != h.l.state.Retired {
		t.Fatal("a later drain replaced the first verdict", err)
	}
}

func TestDrainFencesAProcessWithoutACollector(t *testing.T) {
	h := newConnectorHarness(t)
	h.stage("operation", Fixture{}.Attempt(), true)
	if _, err := h.c.Drain(context.Background(), DrainCommand{}); failureOf(t, err).Code != "PROCESS_OUTCOME_UNKNOWN" || h.l.state.Retired == nil {
		t.Fatal("collector-less process passed retirement", err)
	}
}

func TestDrainFencesWhenItsContextEnds(t *testing.T) {
	h := newConnectorHarness(t)
	h.stage("operation", Fixture{CollectionDone: make(chan struct{})}.Attempt(), true)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := h.c.Drain(ctx, DrainCommand{}); err == nil || !h.l.state.Frozen {
		t.Fatal("cancelled drain did not fence")
	}
}

func TestDrainStopsOriginalChildrenBeforeWaitingForSettlement(t *testing.T) {
	h := newConnectorHarness(t)
	first := newOwnedFixture(t, nil, nil, true)
	second := newOwnedFixture(t, nil, nil, true)
	requested := make(chan struct{}, 2)
	release := make(chan struct{})
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	for id, f := range map[string]ownedFixture{"first": first, "second": second} {
		f.child.beforeCancel = func() { requested <- struct{}{}; <-release }
		p := Fixture{Service: f.s, CollectionDone: make(chan struct{})}.Attempt()
		h.stage(id, p, false)
	}
	drained := make(chan error, 1)
	go func() { _, err := h.c.Drain(ctx, DrainCommand{}); drained <- err }()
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
	for id, r := range h.l.records {
		<-r.attempt.cancelDone
		h.l.With(func(held repo.LedgerHeld[*Attempt]) {
			held.Settle(id, true)
			close(r.attempt.collectionDone)
		})
	}
	if err := <-drained; err != nil || first.child.cancels != 1 || second.child.cancels != 1 {
		t.Fatal("drain did not stop both children once", err)
	}
}

func TestDrainNeverRepeatsAnUnknownStop(t *testing.T) {
	h := newConnectorHarness(t)
	f := newOwnedFixture(t, nil, nil, true)
	f.child.cancelStatus = processdomain.CancelStatusUnknown
	p := Fixture{Service: f.s, CollectionDone: make(chan struct{})}.Attempt()
	h.stage("operation", p, false)
	h.c.stopForDrain(t.Context(), p)
	close(p.collectionDone)
	if _, err := h.c.Drain(t.Context(), DrainCommand{}); err == nil || !p.cancelUnknown || f.child.cancels != 1 {
		t.Fatal("unknown stop was repeated or settled", err)
	}
}
