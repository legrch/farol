package process

import (
	"context"
	"errors"
	"testing"
	"time"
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

func commandsEnded(t *testing.T, ctx context.Context, c *Connector, wait bool) bool {
	t.Helper()
	out, err := c.Ended(ctx, EndedQuery{Wait: wait})
	if err != nil {
		t.Fatal(err)
	}
	return out.Ended
}

// A command runs until its collection is over, and has ended after it only where
// that is known: its result is, or its service saw the end of the child or
// never asked for one.
func TestACommandHasEndedOnlyWhereItIsKnown(t *testing.T) {
	over := make(chan struct{})
	close(over)
	ran := newOwnedFixture(t, nil, nil, true)
	completeOwned(t, ran)
	left := newOwnedFixture(t, nil, nil, true)
	never := newOwnedFixture(t, nil, nil, false)
	result := TerminalResult{Scope: connectorScopeDouble(), Intent: Intent{OperationID: "operation"}}
	for name, row := range map[string]struct {
		attempt Fixture
		ended   bool
	}{
		"starting":               {Fixture{}, false},
		"running":                {Fixture{Service: left.s, CollectionDone: make(chan struct{})}, false},
		"its result is kept":     {Fixture{Service: left.s, Result: &result, CollectionDone: over}, true},
		"its output is released": {Fixture{CollectionDone: over}, true},
		"its end was seen":       {Fixture{Service: ran.s, CollectionDone: over}, true},
		"its end is not known":   {Fixture{Service: left.s, CollectionDone: over}, false},
		"no child was asked for": {Fixture{Service: never.s, CollectionDone: over}, true},
	} {
		h := newConnectorHarness(t)
		h.stage("operation", row.attempt.Attempt(), true)
		if got := commandsEnded(t, context.Background(), h.c, false); got != row.ended {
			t.Errorf("%s: ended %t", name, got)
		}
	}
	if !commandsEnded(t, context.Background(), newConnectorHarness(t).c, false) || !commandsEnded(t, context.Background(), nil, true) {
		t.Error("nothing was started")
	}
}

// A start whose child is not known may have left one. One that was refused has not.
func TestAStartWithoutAChild(t *testing.T) {
	for name, row := range map[string]struct {
		err   error
		ended bool
	}{
		"refused": {&NativeFailure{}, true},
		"unknown": {&NativeFailure{Unknown: true}, false},
	} {
		s, _, _, _, p := setup(t)
		p.err = row.err
		if _, err := s.Dispatch(context.Background(), DispatchCommand{"operation"}); err == nil {
			t.Fatal(name, "started")
		}
		if s.over() != row.ended {
			t.Errorf("%s: over %t", name, !row.ended)
		}
	}
}

func TestTheWaitForACommandHasItsBounds(t *testing.T) {
	h := newConnectorHarness(t)
	running := make(chan struct{})
	h.stage("operation", Fixture{CollectionDone: running}.Attempt(), true)
	bounded, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if commandsEnded(t, bounded, h.c, true) {
		t.Fatal("a running command has ended")
	}
	time.AfterFunc(20*time.Millisecond, func() { close(running) })
	if !commandsEnded(t, context.Background(), h.c, true) {
		t.Fatal("the end was not waited for")
	}
}
