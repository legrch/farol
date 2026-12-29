package process

import (
	"context"
	"errors"
	"testing"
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
