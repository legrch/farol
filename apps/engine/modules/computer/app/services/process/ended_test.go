package process

import (
	"context"
	"testing"
	"time"
)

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
		"refused": {fail("PROCESS_UNAVAILABLE", false), true},
		"unknown": {fail("PROCESS_OUTCOME_UNKNOWN", true), false},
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
