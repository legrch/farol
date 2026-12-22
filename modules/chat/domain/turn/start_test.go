package turn

import "testing"

func TestAThreadHasOneCurrentTurnOrSummary(t *testing.T) {
	route, running, _ := runningTurn(t, "t", "a")
	route, second := admittedTurn(t, route, "t", "b")
	next, step := route.Claim(second)
	if step != (Step{Code: ThreadBusy, Release: true}) || next.Active() != 1 {
		t.Fatal(step)
	}
	summarized, _, _ := Route{}.Summarize("t")
	summarized, held := receive(t, summarized, "t", "c")
	summarized, _ = summarized.Admit(held, RecordAdmitted, now)
	if _, step := summarized.Claim(held); step != (Step{Code: ThreadBusy, Release: true}) {
		t.Fatal("claimed during a summary", step)
	}
	ended, _ := route.Settle(running, Page{State: PageUnknown})
	if _, step := ended.Claim(second); step != (Step{}) {
		t.Fatal("an unknown turn fenced the next one", step)
	}
	if _, step := ended.Drain().Claim(second); step != (Step{Code: ProviderClosed, Release: true}) {
		t.Fatal(step)
	}
}

func TestEpochsOnlyIncrease(t *testing.T) {
	var route Route
	for n := range uint64(3) {
		next, id, epoch := startedTurn(t, route, "t", "a")
		if epoch != n+1 || next.Epoch("t") != epoch || next.Epoch("other") != 0 {
			t.Fatal(epoch)
		}
		// The task closed and the thread admitted again keeps counting.
		route, _ = next.Settle(id, Page{State: PageCompleted})
	}
}

func TestStepsOutOfOrderAreRefused(t *testing.T) {
	route, id := receive(t, Route{}, "t", "a")
	for name, code := range map[string]Code{
		"claim":   func() Code { _, s := route.Claim(id); return s.Code }(),
		"advance": func() Code { _, s := route.Advance(id); return s.Code }(),
		"start":   func() Code { _, s := route.Start(id); return s.Code }(),
	} {
		if code != TurnState {
			t.Error(name, code)
		}
	}
	admitted, _ := route.Admit(id, RecordAdmitted, now)
	claimed, _ := admitted.Claim(id)
	if _, step := claimed.Start(id); step.Code != TurnState {
		t.Error("started without an epoch", step)
	}
	numbered, _ := claimed.Advance(id)
	if _, step := numbered.Advance(id); step.Code != TurnState {
		t.Error("numbered twice", step)
	}
}

func TestRefusedAdmission(t *testing.T) {
	route, id := admittedTurn(t, Route{}, "t", "a")
	claimed, _ := route.Claim(id)
	numbered, _ := claimed.Advance(id)
	next, settlement := numbered.Refuse(id, "TASK_ROUTE_UNAVAILABLE")
	want := Settlement{Host: HostFailed, Code: "TASK_ROUTE_UNAVAILABLE", Release: true}
	if settlement != want || next.Active() != 0 || next.Held("t") || next.Epoch("t") != 1 {
		t.Fatal(settlement)
	}
	gone, _ := numbered.Expire(now.Add(Lifetime))
	if _, settlement := gone.Refuse(id, "X"); settlement != (Settlement{Release: true}) {
		t.Fatal("the host already heard the end", settlement)
	}
	if _, settlement := route.Refuse(id, "X"); settlement != (Settlement{}) {
		t.Fatal("refused before the claim", settlement)
	}
}
