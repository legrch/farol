package turn

import (
	"slices"
	"testing"
)

// Every page end against every stream under every Cancel, composed as the
// table's settle note says.
func TestSettleCells(t *testing.T) {
	table := routeTable(t).Settle
	for name, cancel := range table.Cancels {
		for _, row := range table.Rows {
			t.Run(name+"/"+row.Page+"/"+row.Stream, func(t *testing.T) {
				stream, known := table.Streams[row.Stream]
				if !known || row.Task[name] == nil {
					t.Fatal("the row names no stream or no task writes")
				}
				start := table.Start
				start.Tools = stream.Tools
				acknowledged := []any{}
				if row.Checkpoint == "acknowledged" {
					acknowledged = []any{"a"}
				}
				events := slices.Concat([]tableStep{start}, stream.Events, cancel.BeforeEnd,
					[]tableStep{{Do: "return", Turn: "a", Page: row.Page, Text: stream.FinalText}},
					cancel.AfterEnd, stream.BeforeHear, []tableStep{
						{Do: "hear", Turn: "a", Expect: map[string]any{"host": row.Host}},
						{Do: "check", Expect: map[string]any{"activeTurns": 0, "held": []any{},
							"task": map[string]any{"t": row.Task[name]}, "record": map[string]any{"a": row.Record},
							"acknowledged": acknowledged}},
					})
				replayEvents(t, events)
			})
		}
	}
}

func TestSettleWithoutProofKeepsTheRecord(t *testing.T) {
	running, id, epoch := runningTurn(t, "t", "a")
	for name, page := range map[string]Page{
		"unknown":      {State: PageUnknown},
		"unnamed":      {State: PageState(9), Code: "X"},
		"completed":    {State: PageCompleted, Matches: true},
		"notSubmitted": {State: PageNotSubmitted},
	} {
		_, settlement := running.Settle(id, page)
		if release := name == "notSubmitted"; settlement.Release != release || settlement.Acknowledge {
			t.Fatalf("%s: %+v", name, settlement)
		}
	}
	// A grant reported as possibly sent outweighs the page's later denial.
	granted, _, grant := running.Grant(id, epoch)
	lost, _ := granted.Report(id, epoch, grant, SendLost)
	if _, settlement := lost.Settle(id, Page{State: PageNotSubmitted}); settlement.Release {
		t.Fatal("released a record after a possible Send")
	}
}

// "Nothing was submitted" releases the record only when no grant can have
// pressed: an unreported one can.
func TestSettleReleasesOnlyWhenNothingMayHaveSent(t *testing.T) {
	running, id, epoch := runningTurn(t, "t", "a")
	granted, _, grant := running.Grant(id, epoch)
	refused := Settlement{Host: HostFailed, Code: ResultInvalid, Task: TaskUnknown}
	released := Settlement{Host: HostFailed, Code: "X", Release: true, Task: TaskIdle}
	for outcome, want := range map[Activation]Settlement{
		0:           refused, // never reported
		SendNothing: released, SendDeclined: released, SendWithheld: released,
		SendPressed: refused, SendLost: refused, SendUnreadable: refused,
	} {
		route := granted
		if outcome != 0 {
			route, _ = granted.Report(id, epoch, grant, outcome)
		}
		next, settlement := route.Settle(id, Page{State: PageNotSubmitted, Code: "X"})
		if settlement != want {
			t.Errorf("outcome %d: %+v, want %+v", outcome, settlement, want)
		}
		// A report that comes after the end better says nothing.
		if after, report := next.Report(id, epoch, grant, SendWithheld); report.Accepted || after.MayHaveSent(id) != next.MayHaveSent(id) {
			t.Error("a late report counted", outcome)
		}
	}
}

// A drain or a close cannot promise that no click follows a grant that is still
// unreported, so even a completed page leaves such a task unknown.
func TestSettleOfAnUnreportedGrantAfterADrainIsUnknown(t *testing.T) {
	running, id, epoch := runningTurn(t, "t", "a")
	granted, _, grant := running.Grant(id, epoch)
	granted, _ = granted.Deliver(id, true)
	reported, _ := granted.Report(id, epoch, grant, SendPressed)
	closed, _ := granted.Close()
	asked, cancellation := closed.Cancel("t", epoch)
	proven, _, _ := asked.Stopped("t", cancellation.Request, StopCancelled)
	completed := Page{State: PageCompleted, Matches: true}
	for name, test := range map[string]struct {
		route Route
		want  Write
	}{
		"running": {granted, TaskIdle}, "drained": {granted.Drain(), TaskUnknown}, "closed": {closed, TaskUnknown},
		"drained but reported": {reported.Drain(), TaskIdle}, "proven stop": {proven, TaskUntouched},
	} {
		_, settlement := test.route.Settle(id, completed)
		if settlement.Task != test.want || settlement.Release {
			t.Error(name, settlement)
		}
	}
}

// The task is told what the turn supports, not what the page claims.
func TestSettleTaskFollowsTheCheckedResult(t *testing.T) {
	running, id, epoch := runningTurn(t, "t", "a")
	answered, _ := running.Deliver(id, true)
	broken, _ := answered.Break(id)
	stopped, _ := running.Cancel("t", epoch)
	for name, test := range map[string]struct {
		route Route
		page  Page
		want  Write
	}{
		"completed":             {answered, Page{State: PageCompleted, Matches: true}, TaskIdle},
		"another answer":        {answered, Page{State: PageCompleted}, TaskUnknown},
		"no answer":             {running, Page{State: PageCompleted, Matches: true}, TaskUnknown},
		"broken stream":         {broken, Page{State: PageCompleted, Matches: true}, TaskUnknown},
		"submitted all along":   {answered, Page{State: PageNotSubmitted}, TaskUnknown},
		"not submitted":         {running, Page{State: PageNotSubmitted}, TaskIdle},
		"cancelled before this": {stopped, Page{State: PageCompleted}, TaskUntouched},
	} {
		if _, settlement := test.route.Settle(id, test.page); settlement.Task != test.want {
			t.Error(name, settlement)
		}
	}
}

func TestSettleNeedsARunningPageOnce(t *testing.T) {
	running, id, _ := runningTurn(t, "t", "a")
	ended, _ := running.Settle(id, Page{State: PageUnknown})
	for _, route := range []Route{ended, {}} {
		if next, settlement := route.Settle(id, Page{State: PageNotSubmitted}); settlement != (Settlement{}) || next.Active() != route.Active() {
			t.Fatal("settled twice")
		}
	}
}
