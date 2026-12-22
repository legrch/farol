package turn

import "testing"

func sentTurn(t *testing.T) (Route, ID, uint64) {
	t.Helper()
	route, id, epoch := runningTurn(t, "t", "a")
	route, _ = route.Grant(id, epoch)
	route, _ = route.Report(id, epoch, SendPressed)
	return route, id, epoch
}

func cancel(t *testing.T, route Route, epoch uint64, want Stop, write Write) Route {
	t.Helper()
	next, answer, written := route.Cancel("t", epoch)
	if answer != want || written != write {
		t.Fatalf("cancel: %s %d, want %s %d", answer, written, want, write)
	}
	return next
}

func stopped(t *testing.T, route Route, epoch uint64, evidence, want Stop, write Write) Route {
	t.Helper()
	next, answer, written := route.Stopped("t", epoch, evidence)
	if answer != want || written != write {
		t.Fatalf("stopped %s: %s %d, want %s %d", evidence, answer, written, want, write)
	}
	return next
}

func TestCancelBeforeASendNeedsNoPage(t *testing.T) {
	route, id, epoch := runningTurn(t, "t", "a")
	// A grant that found nothing to press leaves the turn unsent.
	route, _ = route.Grant(id, epoch)
	route, _ = route.Report(id, epoch, SendNothing)
	next := cancel(t, route, epoch, StopCancelled, TaskCancelled)
	if _, permit := next.Grant(id, epoch); permit != DeniedCancelled {
		t.Fatal(permit)
	}
	cancel(t, next, epoch, StopIdle, TaskUntouched)
	_, settlement := next.Settle(id, Page{State: PageNotSubmitted})
	if settlement.Task != TaskUntouched || !settlement.Release {
		t.Fatal(settlement)
	}
}

func TestCancelRefusalsHaveNoEffect(t *testing.T) {
	cancel(t, Route{}, 0, StopChanged, TaskUntouched)
	route, id, epoch := sentTurn(t)
	cancel(t, route, epoch+1, StopChanged, TaskUntouched)
	cancel(t, route, 0, StopChanged, TaskUntouched)
	settled, _ := route.Settle(id, Page{State: PageCompleted})
	cancel(t, settled, epoch, StopChanged, TaskUntouched)
	// A turn that is being admitted has no page of its own yet.
	admitting, next := admittedTurn(t, settled, "t", "b")
	admitting, _ = admitting.Claim(next)
	admitting, step := admitting.Advance(next)
	cancel(t, admitting, step.Epoch, StopChanged, TaskUntouched)
	cancel(t, admitting, epoch, StopChanged, TaskUntouched)
	admitting, _ = admitting.Start(next)
	if _, permit := admitting.Grant(next, step.Epoch); permit != Granted {
		t.Fatal(permit)
	}
}

func TestStopEvidence(t *testing.T) {
	route, id, epoch := sentTurn(t)
	stopped(t, route, epoch, StopCancelled, StopChanged, TaskUntouched)
	asked := cancel(t, route, epoch, StopAsk, TaskUntouched)
	stopped(t, asked, epoch+1, StopCancelled, StopChanged, TaskUntouched)
	for _, refusal := range []Stop{StopChanged, StopUnbound, StopIdle} {
		again := stopped(t, asked, epoch, refusal, refusal, TaskUntouched)
		cancel(t, again, epoch, StopAsk, TaskUntouched)
	}
	// Anything but proof or a refusal is unknown.
	for _, evidence := range []Stop{StopUnknown, StopAsk, ""} {
		unknown := stopped(t, asked, epoch, evidence, StopUnknown, TaskUnknown)
		if _, settlement := unknown.Settle(id, Page{State: PageCompleted}); settlement.Task != TaskUnknown {
			t.Fatal("an unknown Stop ended idle", settlement)
		}
		// A later refusal does not weaken it; only a proof replaces it.
		later := cancel(t, unknown, epoch, StopAsk, TaskUntouched)
		later = stopped(t, later, epoch, StopIdle, StopIdle, TaskUntouched)
		if _, settlement := later.Settle(id, Page{State: PageCompleted}); settlement.Task != TaskUnknown {
			t.Fatal(settlement)
		}
		later = cancel(t, unknown, epoch, StopAsk, TaskUntouched)
		stopped(t, later, epoch, StopCancelled, StopCancelled, TaskCancelled)
	}
	proven := stopped(t, asked, epoch, StopCancelled, StopCancelled, TaskCancelled)
	cancel(t, proven, epoch, StopIdle, TaskUntouched)
	stopped(t, proven, epoch, StopUnknown, StopChanged, TaskUntouched)
}

func TestStopEvidenceAfterTheTurnSettled(t *testing.T) {
	route, id, epoch := sentTurn(t)
	asked := cancel(t, route, epoch, StopAsk, TaskUntouched)
	settled, settlement := asked.Settle(id, Page{State: PageCompleted})
	if settlement.Task != TaskIdle {
		t.Fatal(settlement)
	}
	stopped(t, settled, epoch, StopCancelled, StopCancelled, TaskCancelled)
	stopped(t, settled, epoch, StopUnknown, StopUnknown, TaskUntouched)
	successor, id, next := startedTurn(t, settled, "t", "b")
	stopped(t, successor, epoch, StopCancelled, StopChanged, TaskUntouched)
	// Old evidence does not answer the successor's own Stop.
	successor, _ = successor.Grant(id, next)
	successor = cancel(t, successor, next, StopAsk, TaskUntouched)
	stopped(t, successor, epoch, StopCancelled, StopChanged, TaskUntouched)
	successor = stopped(t, successor, next, StopCancelled, StopCancelled, TaskCancelled)
	// Nor does an old Cancel learn what became of it, and a cancelled turn that
	// ended is no longer there to stop.
	cancel(t, successor, epoch, StopChanged, TaskUntouched)
	ended, _ := successor.Settle(id, Page{State: PageNotSubmitted})
	cancel(t, ended, next, StopChanged, TaskUntouched)
}
