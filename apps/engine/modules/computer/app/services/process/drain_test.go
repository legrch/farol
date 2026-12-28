package process

import (
	"context"
	"errors"
	"strings"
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
// that is known: its result is, or its child shows its end or was never asked
// for. The notification that a collection waits for shows none.
func TestACommandHasEndedOnlyWhereItIsKnown(t *testing.T) {
	over := make(chan struct{})
	close(over)
	ran := newOwnedFixture(t, nil, nil, true)
	completeOwned(t, ran)
	left := newOwnedFixture(t, nil, nil, true)
	left.child.running = true
	notified := newOwnedFixture(t, nil, nil, true)
	notified.child.mutate = leavesProcesses
	completeOwned(t, notified)
	_ = refuseOwned(t, notified.s)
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
		"its tree is not known":  {Fixture{Service: notified.s, CollectionDone: over}, false},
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

// leavesProcesses is the end of a command whose supervisor could not clear its
// tree: the root has exited and the supervisor is not known to have.
func leavesProcesses(_ int, o *Observation) {
	o.Supervisor, o.GroupCleanup, o.DescendantCleanup = SupervisorUnknown, CleanupUnverified, CleanupUnverified
}

// The collection of a started command closes whatever became of it. What it left
// decides whether the command has ended, not what the engine is unsure of.
func TestACollectedCommandHasEndedOnlyWhereItsTreeHas(t *testing.T) {
	ctx := context.Background()
	for name, row := range map[string]struct {
		before func(*testing.T, ownedFixture, *Attempt)
		after  func(ownedFixture)
		kept   bool
		ended  bool
	}{
		"clean":          {kept: true, ended: true},
		"processes left": {before: func(_ *testing.T, f ownedFixture, _ *Attempt) { f.child.mutate = leavesProcesses }},
		"root not seen": {before: func(_ *testing.T, f ownedFixture, _ *Attempt) {
			f.child.mutate = func(_ int, o *Observation) {
				leavesProcesses(0, o)
				o.Root, o.Waited, o.ExitCode, o.OutputDrained = RootRunning, false, nil, false
			}
		}},
		"processes left, a cancel lost its answer": {before: func(_ *testing.T, f ownedFixture, p *Attempt) {
			f.child.mutate = leavesProcesses
			Edit(p, func(state *Fixture) { state.CancelUnknown = true })
		}},
		"clean, a cancel lost its answer": {before: func(_ *testing.T, _ ownedFixture, p *Attempt) {
			Edit(p, func(state *Fixture) { state.CancelUnknown = true })
		}, ended: true},
		"clean, an earlier read failed": {before: func(t *testing.T, f ownedFixture, _ *Attempt) {
			f.child.readError = &NativeFailure{Unknown: true}
			if _, err := f.s.Output(ctx, OutputCommand{Handle: "owned-child"}); err == nil || !f.s.uncertain {
				t.Fatal("the read did not fail", err)
			}
			f.child.readError = nil
		}, ended: true},
		"clean, the capture was refused": {before: func(_ *testing.T, f ownedFixture, _ *Attempt) { f.child.readError = &NativeFailure{} },
			after: func(f ownedFixture) { f.child.readError = nil }, ended: true},
		"the child cannot be read": {before: func(_ *testing.T, f ownedFixture, _ *Attempt) { f.child.readError = &NativeFailure{} }},
	} {
		t.Run(name, func(t *testing.T) {
			h := newConnectorHarness(t)
			h.d.Journal = &publisherDouble{digest: strings.Repeat("c", 64), l: h.l}
			c := NewConnector(h.d)
			f := newOwnedFixture(t, []byte("out"), nil, true)
			p := Fixture{Origin: connectorScopeDouble(), Service: f.s, CollectionDone: make(chan struct{})}.Attempt()
			h.stage("operation", p, false)
			if row.before != nil {
				row.before(t, f, p)
			}
			c.collect(p, f.s, "operation")
			if row.after != nil {
				row.after(f)
			}
			if kept := h.inspect(p); (kept.Result != nil) != row.kept {
				t.Fatal("the result", kept.Result, kept.CollectionErr)
			}
			// It is asked at this moment too, with no time left to wait.
			over, cancel := context.WithCancel(ctx)
			cancel()
			if commandsEnded(t, over, c, false) != row.ended || commandsEnded(t, ctx, c, true) != row.ended {
				t.Fatal("ended is not", row.ended)
			}
		})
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
		if s.over(context.Background()) != row.ended {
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
