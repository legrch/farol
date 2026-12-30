package start

import (
	"context"
	"fmt"
	"testing"
	"testing/synctest"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func opened(source, kind string) string { return source + " " + kind + " pending" }

func closedRow(kind string, end capability.ConnectorEnd) string {
	return fmt.Sprintf("%s %q %v", kind, end.Code, end.Lost)
}

var (
	failedStart  = capability.ConnectorEnd{Code: string(connector.RefusedStart)}
	unknownStart = capability.ConnectorEnd{Code: string(connector.RefusedUnknown), Lost: true}
)

// sentAndWithdrawn runs a start which is withdrawn while its client starts.
func sentAndWithdrawn(t *testing.T) (*world, *Service) {
	t.Helper()
	w, s := newWorld(t, "stopped")
	w.hooks["start"] = func() { withdraw(t, w, s) }
	if outcome := run(t, s, StartCommand{}); outcome.Code != string(connector.RefusedUnknown) {
		t.Fatal(outcome.Status, outcome.Code, w.calls())
	}
	clear(w.hooks)
	w.wrote(t, opened(capability.LogOwner, capability.LogStart))
	return w, s
}

func signalClosed(t *testing.T, s *Service) {
	t.Helper()
	if _, err := s.Signal(context.Background(), SignalCommand{Signal: closed}); err != nil {
		t.Fatal(err)
	}
}

// The Stop which overtook a sent start decides the end of its row. The start
// does not wait for that Stop, which waits for the start.
func TestTheStopEndsTheRowOfTheSentStartItOvertook(t *testing.T) {
	for _, kind := range []string{capability.LogStart, capability.LogRepair} {
		for fails, end := range map[string]capability.ConnectorEnd{"": failedStart, "confirm-stop": unknownStart} {
			t.Run(kind+" "+fails, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					w, s := newWorld(t, "stopped")
					intent := connector.StartByOwner
					if kind == capability.LogRepair {
						intent = connector.RepairByOwner
						w, s = connected(t)
					}
					var stopped <-chan Outcome
					w.hooks["start"] = func() {
						w.answers["confirm-stop"] = fails
						stopped = stopAside(t, s, context.Background(), StopCommand{Owner: true})
						synctest.Wait()
					}
					started := run(t, s, StartCommand{Intent: intent})
					outcome := <-stopped
					if started.Code != string(connector.RefusedUnknown) || (outcome.Status == connector.RecordDone) != (fails == "") {
						t.Fatal(started.Status, started.Code, outcome.Status, outcome.Code, w.calls())
					}
					stopEnded := capability.ConnectorEnd{}
					if fails != "" {
						stopEnded = capability.ConnectorEnd{Code: string(connector.RefusedStopUnconfirmed), Lost: true}
					}
					w.wrote(t, opened(capability.LogOwner, kind), opened(capability.LogOwner, capability.LogStop),
						closedRow(capability.LogStop, stopEnded), closedRow(kind, end))

					// The row is ended: no later halt or close ends it again.
					clear(w.hooks)
					clear(w.answers)
					stop(t, s, context.Background(), StopCommand{Owner: true})
					signalClosed(t, s)
					w.wrote(t, opened(capability.LogOwner, capability.LogStop), closedRow(capability.LogStop, capability.ConnectorEnd{}))
				})
			})
		}
	}
}

// A halt which did not wait for the start to its end has decided already.
func TestAStartWhichEndsAfterItsHaltStillEndsItsRow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, s := newWorld(t, "stopped")
		release := make(chan struct{})
		w.hooks["start"] = func() { <-release }
		started := make(chan Outcome, 1)
		go func() { started <- run(t, s, StartCommand{}) }()
		synctest.Wait()
		ctx, cancel := context.WithCancel(context.Background())
		stopped := stopAside(t, s, ctx, StopCommand{Owner: true})
		synctest.Wait()
		cancel()
		unconfirmedStop(t, "a start that does not end in time", <-stopped)
		w.wrote(t, opened(capability.LogOwner, capability.LogStart), opened(capability.LogOwner, capability.LogStop),
			closedRow(capability.LogStop, capability.ConnectorEnd{Code: string(connector.RefusedStopUnconfirmed), Lost: true}))
		close(release)
		<-started
		w.wrote(t, closedRow(capability.LogStart, unknownStart))
	})
}

func TestARowNoStopTookEndsUnknownAtTheClose(t *testing.T) {
	w, s := sentAndWithdrawn(t)
	signalClosed(t, s)
	w.wrote(t, closedRow(capability.LogStart, unknownStart))
	signalClosed(t, s)
	w.wrote(t)

	// And where the close came first.
	w, s = newWorld(t, "stopped")
	w.hooks["start"] = func() {
		withdraw(t, w, s)
		signalClosed(t, s)
	}
	run(t, s, StartCommand{})
	w.wrote(t, opened(capability.LogOwner, capability.LogStart), closedRow(capability.LogStart, unknownStart))
}

// A Quit closes the supervision before its Stop halts: that Stop still decides,
// and only a second close gives up on one that never came.
func TestTheCloseOfAQuitLeavesTheRowToItsStop(t *testing.T) {
	w, s := sentAndWithdrawn(t)
	w.closed = true
	signalClosed(t, s)
	w.wrote(t)
	stop(t, s, context.Background(), StopCommand{})
	w.wrote(t, opened(capability.LogFarol, capability.LogStop), closedRow(capability.LogStop, capability.ConnectorEnd{}),
		closedRow(capability.LogStart, failedStart))

	w, s = sentAndWithdrawn(t)
	w.closed = true
	signalClosed(t, s)
	signalClosed(t, s)
	w.wrote(t, closedRow(capability.LogStart, unknownStart))
}

// The start of the window's folder flow is Farol's.
func TestTheRowSaysWhoAskedForAStart(t *testing.T) {
	for _, row := range []struct {
		command StartCommand
		source  string
	}{
		{StartCommand{}, capability.LogOwner},
		{StartCommand{Intent: connector.ResumeAtLaunch}, capability.LogFarol},
		{StartCommand{Intent: connector.StartAfterChange}, capability.LogFarol},
	} {
		w, s := newWorld(t, "stopped")
		if outcome := run(t, s, row.command); outcome.Status != connector.RecordDone {
			t.Fatal(outcome)
		}
		w.wrote(t, opened(row.source, capability.LogStart), closedRow(capability.LogStart, capability.ConnectorEnd{}))
	}
}
