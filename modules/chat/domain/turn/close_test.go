package turn

import (
	"testing"
	"time"
)

func TestEndFreesTheSlotAndLeavesThePageItsThread(t *testing.T) {
	for code, end := range map[Code]func(Route, ID) (Route, Ending){
		HostLost: func(r Route, id ID) (Route, Ending) { return r.Lost(id, r.turns[id].round) },
		TurnExpired: func(r Route, _ ID) (Route, Ending) {
			return onlyEnding(t)(r.Expire(now.Add(Lifetime)))
		},
		ProviderClosed: func(r Route, _ ID) (Route, Ending) { return onlyEnding(t)(r.Close()) },
	} {
		route, id, _ := runningTurn(t, "t", "a")
		route, call := called(t, route, id, first16)
		next, ending := end(route, id)
		want := Ending{Turn: id, Round: route.turns[id].round, Code: code, Call: call.ID}
		if ending != want || next.Active() != 0 || !next.Held("t") {
			t.Fatal(ending)
		}
		if _, again := next.Lost(id, route.turns[id].round); again != (Ending{}) {
			t.Fatal(again)
		}
		settled, settlement := next.Settle(id, Page{State: PageCompleted})
		if settlement.Host != HostNothing || settled.Held("t") {
			t.Fatal(settlement)
		}
	}
}

func onlyEnding(t *testing.T) func(Route, []Ending) (Route, Ending) {
	return func(route Route, endings []Ending) (Route, Ending) {
		t.Helper()
		if len(endings) != 1 {
			t.Fatal(endings)
		}
		return route, endings[0]
	}
}

// A connection lost under an earlier response, told late, says nothing about the
// response that is open now.
func TestOnlyTheOpenResponseCanBeLost(t *testing.T) {
	route, id, _ := runningTurn(t, "t", "a")
	first := route.turns[id].round
	route, call := called(t, route, id, first16)
	route, reply := route.Output(id, replayOf(call))
	next, ending := route.Lost(id, first)
	if ending != (Ending{}) || next.Active() != 1 {
		t.Fatal(ending)
	}
	if _, ending := route.Lost(id, 0); ending != (Ending{}) {
		t.Fatal(ending)
	}
	// The ending names the continuation's response, not the first one.
	if _, ending := route.Lost(id, reply.Round); ending.Code != HostLost || ending.Round != reply.Round {
		t.Fatal(ending)
	}
}

func TestEndBeforeThePageReleasesTheRecord(t *testing.T) {
	route, id := admittedTurn(t, Route{}, "t", "a")
	next, ending := route.Lost(id, route.turns[id].round)
	if !ending.Release || next.Held("t") {
		t.Fatal(ending)
	}
	if _, step := next.Claim(id); step != (Step{Code: TurnState}) {
		t.Fatal(step)
	}
	claimed, _ := route.Claim(id)
	if _, ending := claimed.Lost(id, claimed.turns[id].round); ending.Release {
		t.Fatal("released a turn whose task is being admitted")
	}
}

func TestExpiryRunsFromTheAdmission(t *testing.T) {
	route, id, _ := runningTurn(t, "t", "a")
	route, call := called(t, route, id, first16)
	route, _ = route.Output(id, replayOf(call))
	if _, endings := route.Expire(now.Add(Lifetime - time.Nanosecond)); len(endings) != 0 {
		t.Fatal(endings)
	}
	next, endings := route.Expire(now.Add(Lifetime))
	if len(endings) != 1 || endings[0].Code != TurnExpired || next.Active() != 0 {
		t.Fatal("a continuation restarted the lifetime", endings)
	}
	reserved, _ := receive(t, Route{}, "t", "a")
	if _, endings := reserved.Expire(now.Add(24 * time.Hour)); len(endings) != 0 {
		t.Fatal("a request not yet admitted has no lifetime", endings)
	}
}

func TestDrainRefusesWhatIsNewAndCloseEndsInOrder(t *testing.T) {
	route, first, _ := runningTurn(t, "t1", "a")
	route, second := admittedTurn(t, route, "t2", "a")
	drained := route.Drain()
	if drained.Active() != 2 {
		t.Fatal(drained.Active())
	}
	if _, _, code := drained.Summarize("t3"); code != ProviderClosed {
		t.Fatal(code)
	}
	if _, settlement := drained.Settle(first, Page{State: PageNotSubmitted}); settlement.Host != HostFailed {
		t.Fatal("a running turn can settle", settlement)
	}
	closed, endings := route.Close()
	if len(endings) != 2 || endings[0].Turn != first || endings[1].Turn != second || closed.Active() != 0 {
		t.Fatal(endings)
	}
	if _, receipt := closed.Receive(requestOf("t3", "a")); receipt.Code != ProviderClosed {
		t.Fatal(receipt)
	}
}
