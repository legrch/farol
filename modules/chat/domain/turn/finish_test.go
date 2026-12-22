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
	if _, settlement := granted.Settle(id, Page{State: PageNotSubmitted}); !settlement.Release {
		t.Fatal("kept the record of an unused grant")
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
