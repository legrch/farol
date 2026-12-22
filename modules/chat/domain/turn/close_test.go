package turn

import (
	"testing"
	"time"
)

func TestEndFreesTheSlotAndLeavesThePageItsThread(t *testing.T) {
	for cause, code := range map[Cause]Code{EndLost: HostLost, EndExpired: TurnExpired, EndClosed: ProviderClosed} {
		route, id, _ := runningTurn(t, "t", "a")
		route, call := called(t, route, id, first16)
		next, ending := route.End(id, cause)
		if ending != (Ending{Turn: id, Code: code, Call: call.ID}) || next.Active() != 0 || !next.Held("t") {
			t.Fatal(ending)
		}
		if _, again := next.End(id, cause); again != (Ending{}) {
			t.Fatal(again)
		}
		settled, settlement := next.Settle(id, Page{State: PageCompleted})
		if settlement.Host != HostNothing || settled.Held("t") {
			t.Fatal(settlement)
		}
	}
}

func TestEndBeforeThePageReleasesTheRecord(t *testing.T) {
	route, id := admittedTurn(t, Route{}, "t", "a")
	next, ending := route.End(id, EndLost)
	if !ending.Release || next.Held("t") {
		t.Fatal(ending)
	}
	if _, step := next.Claim(id); step != (Step{Code: TurnState}) {
		t.Fatal(step)
	}
	claimed, _ := route.Claim(id)
	if _, ending := claimed.End(id, EndLost); ending.Release {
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
	if _, code := drained.Summarize("t3"); code != ProviderClosed {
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
