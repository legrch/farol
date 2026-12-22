package turn

import (
	"slices"
	"testing"
)

func sentTurn(t *testing.T) (Route, ID, uint64) {
	t.Helper()
	route, id, epoch := runningTurn(t, "t", "a")
	route, _, grant := route.Grant(id, epoch)
	route, _ = route.Report(id, epoch, grant, SendPressed)
	return route, id, epoch
}

func cancel(t *testing.T, route Route, epoch uint64, want Stop, write Write) (Route, StopID) {
	t.Helper()
	next, answer := route.Cancel("t", epoch)
	if answer.Stop != want || answer.Task != write || (answer.Request != 0) != (want == StopAsk || want == StopJoin) {
		t.Fatalf("cancel: %+v, want %s %d", answer, want, write)
	}
	return next, answer.Request
}

func stopped(t *testing.T, route Route, request StopID, evidence, want Stop, write Write) Route {
	t.Helper()
	next, answer, written := route.Stopped("t", request, evidence)
	if answer != want || written != write {
		t.Fatalf("stopped %s: %s %d, want %s %d", evidence, answer, written, want, write)
	}
	return next
}

func denied(t *testing.T, route Route, id ID, epoch uint64) {
	t.Helper()
	if _, permit, grant := route.Grant(id, epoch); permit != DeniedCancelled || grant != 0 {
		t.Fatalf("grant beside a Stop: %d %d", permit, grant)
	}
}

func TestCancelBeforeASendNeedsNoPage(t *testing.T) {
	route, id, epoch := runningTurn(t, "t", "a")
	// A grant that found nothing to press leaves the turn unsent.
	route, _, grant := route.Grant(id, epoch)
	route, _ = route.Report(id, epoch, grant, SendNothing)
	next, _ := cancel(t, route, epoch, StopCancelled, TaskCancelled)
	denied(t, next, id, epoch)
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
	if _, permit, _ := admitting.Grant(next, step.Epoch); permit != Granted {
		t.Fatal(permit)
	}
}

// A Send that is found to have pressed nothing does not undo a click the Stop
// may have made: every write up to Settle, for each way the page can answer.
func TestAnUnknownStopIsUndoneOnlyByThePage(t *testing.T) {
	for name, test := range map[string]struct {
		second, answer Stop
		write          Write
		writes         []Write
	}{
		"changed": {StopChanged, StopChanged, TaskUntouched, []Write{TaskUnknown, TaskUnknown}},
		"unbound": {StopUnbound, StopUnbound, TaskUntouched, []Write{TaskUnknown, TaskUnknown}},
		"idle":    {StopIdle, StopIdle, TaskUntouched, []Write{TaskUnknown, TaskUnknown}},
		"unknown": {StopUnknown, StopUnknown, TaskUnknown, []Write{TaskUnknown, TaskUnknown, TaskUnknown}},
		"proven":  {StopCancelled, StopCancelled, TaskCancelled, []Write{TaskUnknown, TaskCancelled}},
	} {
		t.Run(name, func(t *testing.T) {
			var writes []Write
			record := func(write Write) {
				if write != TaskUntouched {
					writes = append(writes, write)
				}
			}
			route, id, epoch := runningTurn(t, "t", "a")
			route, _, grant := route.Grant(id, epoch)
			route, first := cancel(t, route, epoch, StopAsk, TaskUntouched)
			route, report := route.Report(id, epoch, grant, SendNothing)
			if !report.Accepted {
				t.Fatal("the report was refused")
			}
			denied(t, route, id, epoch)
			route = stopped(t, route, first, StopUnknown, StopUnknown, TaskUnknown)
			record(TaskUnknown)
			// Nothing may have been sent, and still only the page can say so.
			route, second := cancel(t, route, epoch, StopAsk, TaskUntouched)
			denied(t, route, id, epoch)
			route = stopped(t, route, second, test.second, test.answer, test.write)
			record(test.write)
			denied(t, route, id, epoch)
			_, settlement := route.Settle(id, Page{State: PageNotSubmitted})
			record(settlement.Task)
			if !slices.Equal(writes, test.writes) || !settlement.Release {
				t.Fatalf("writes %v release %v, want %v", writes, settlement.Release, test.writes)
			}
		})
	}
}

func TestOneStopIsOutAtATime(t *testing.T) {
	route, id, epoch := runningTurn(t, "t", "a")
	route, _, grant := route.Grant(id, epoch)
	asked, first := cancel(t, route, epoch, StopAsk, TaskUntouched)
	joined, again := cancel(t, asked, epoch, StopJoin, TaskUntouched)
	if again != first {
		t.Fatal(first, again)
	}
	// Whatever the Send reports, nothing more is granted while the Stop is out.
	for _, outcome := range []Activation{SendNothing, SendPressed, SendDeclined, SendLost} {
		reported, _ := joined.Report(id, epoch, grant, outcome)
		denied(t, reported, id, epoch)
		cancel(t, reported, epoch, StopJoin, TaskUntouched)
	}
	joined, _ = joined.Report(id, epoch, grant, SendNothing)
	// The one answer is the joined Cancel's too: nothing is left out after it.
	refused := stopped(t, joined, first, StopIdle, StopIdle, TaskUntouched)
	stopped(t, refused, first, StopCancelled, StopChanged, TaskUntouched)
	if _, permit, _ := refused.Grant(id, epoch); permit != Granted {
		t.Fatal("a refused Stop leaves no fence", permit)
	}
	// An answer to an earlier request is not the answer to this one.
	granted, _, _ := refused.Grant(id, epoch)
	later, second := cancel(t, granted, epoch, StopAsk, TaskUntouched)
	if second <= first {
		t.Fatal(first, second)
	}
	stopped(t, later, first, StopCancelled, StopChanged, TaskUntouched)
	stopped(t, later, 0, StopCancelled, StopChanged, TaskUntouched)
	stopped(t, route, 0, StopCancelled, StopChanged, TaskUntouched)
	stopped(t, later, second, StopCancelled, StopCancelled, TaskCancelled)
}

func TestStopEvidence(t *testing.T) {
	route, id, epoch := sentTurn(t)
	asked, request := cancel(t, route, epoch, StopAsk, TaskUntouched)
	// Anything but proof or a refusal is unknown.
	for _, evidence := range []Stop{StopUnknown, StopAsk, StopJoin, ""} {
		unknown := stopped(t, asked, request, evidence, StopUnknown, TaskUnknown)
		if _, settlement := unknown.Settle(id, Page{State: PageCompleted}); settlement.Task != TaskUnknown {
			t.Fatal("an unknown Stop ended idle", settlement)
		}
	}
	proven := stopped(t, asked, request, StopCancelled, StopCancelled, TaskCancelled)
	cancel(t, proven, epoch, StopIdle, TaskUntouched)
	stopped(t, proven, request, StopUnknown, StopChanged, TaskUntouched)
}

func TestAStopOutAtSettleStaysUntilTheNextTurn(t *testing.T) {
	route, id, epoch := sentTurn(t)
	asked, request := cancel(t, route, epoch, StopAsk, TaskUntouched)
	settled, settlement := asked.Settle(id, Page{State: PageCompleted})
	// A completion with no answer delivered is not believed.
	if settlement.Task != TaskUnknown {
		t.Fatal(settlement)
	}
	// The page's canceller still runs: a second Cancel shares its answer.
	cancel(t, settled, epoch, StopJoin, TaskUntouched)
	stopped(t, settled, request, StopCancelled, StopCancelled, TaskCancelled)
	over := stopped(t, settled, request, StopUnknown, StopUnknown, TaskUntouched)
	cancel(t, over, epoch, StopChanged, TaskUntouched)
	// The next turn claimed but not numbered has not replaced it yet.
	claimed, next := admittedTurn(t, settled, "t", "b")
	claimed, _ = claimed.Claim(next)
	stopped(t, claimed, request, StopCancelled, StopCancelled, TaskCancelled)
	stopped(t, claimed, request, StopUnknown, StopUnknown, TaskUntouched)
	successor, id, number := startedTurn(t, settled, "t", "b")
	stopped(t, successor, request, StopCancelled, StopChanged, TaskUntouched)
	cancel(t, successor, epoch, StopChanged, TaskUntouched)
	// The successor's Stop is its own, and the old answer is not it.
	successor, _, _ = successor.Grant(id, number)
	successor, own := cancel(t, successor, number, StopAsk, TaskUntouched)
	stopped(t, successor, request, StopCancelled, StopChanged, TaskUntouched)
	successor = stopped(t, successor, own, StopCancelled, StopCancelled, TaskCancelled)
	cancel(t, successor, epoch, StopChanged, TaskUntouched)
	ended, _ := successor.Settle(id, Page{State: PageNotSubmitted})
	cancel(t, ended, number, StopChanged, TaskUntouched)
}
