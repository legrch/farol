package turn

import (
	"slices"
	"strings"
	"testing"
)

const first16, second16 = "1111111111111111", "2222222222222222"

func called(t *testing.T, route Route, id ID, entropy string) (Route, Echo) {
	t.Helper()
	digest := sum("call" + entropy)
	next, issue := route.Call(id, entropy, digest)
	if issue.Code != "" {
		t.Fatal(issue)
	}
	return next, Echo{ID: issue.CallID, Digest: digest}
}

func replayOf(calls ...Echo) Replay {
	value := Replay{Key: key("t", "a"), Binding: sum("binding|" + key("t", "a")), Calls: calls}
	for _, call := range calls {
		value.Outputs = append(value.Outputs, Echo{ID: call.ID, Digest: sum("out" + call.ID)})
	}
	return value
}

func TestOnePendingCallNamedByTurnAndEntropy(t *testing.T) {
	route, id, _ := runningTurn(t, "t", "a")
	route, call := called(t, route, id, first16)
	if want := "farol_call_" + key("t", "a")[:16] + first16; call.ID != want {
		t.Fatal(call.ID, want)
	}
	if pending, ok := route.Pending(id); !ok || pending != call.ID {
		t.Fatal(pending)
	}
	if _, issue := route.Call(id, second16, sum("x")); issue != (Issue{Code: CallState}) {
		t.Fatal("a second pending call", issue)
	}
}

func TestCallRefusals(t *testing.T) {
	route, id, _ := runningTurn(t, "t", "a")
	broken, _ := route.Break(id)
	ended, _ := route.Lost(id, route.turns[id].round)
	answered, call := called(t, route, id, first16)
	answered, _ = answered.Output(id, replayOf(call))
	for name, test := range map[string]struct {
		route           Route
		entropy, digest string
		want            Code
	}{
		"broken":  {broken, second16, sum("x"), StreamInvalid},
		"ended":   {ended, second16, sum("x"), CallState},
		"drained": {route.Drain(), second16, sum("x"), CallState},
		"short":   {route, "11", sum("x"), CallState},
		"letters": {route, strings.Repeat("z", 16), sum("x"), CallState},
		"digest":  {route, second16, "x", CallState},
		"again":   {answered, first16, sum("x"), CallState},
	} {
		if _, issue := test.route.Call(id, test.entropy, test.digest); issue != (Issue{Code: test.want}) {
			t.Error(name, issue)
		}
	}
}

func TestAnOutputIsAcceptedOnceAndEveryRefusalLeavesTheCallPending(t *testing.T) {
	route, id, _ := runningTurn(t, "t", "a")
	route, one := called(t, route, id, first16)
	route, _ = route.Output(id, replayOf(one))
	route, two := called(t, route, id, second16)
	good := replayOf(one, two)
	change := func(edit func(*Replay)) Replay {
		value := good
		value.Calls, value.Outputs = slices.Clone(good.Calls), slices.Clone(good.Outputs)
		edit(&value)
		return value
	}
	for name, test := range map[string]struct {
		replay Replay
		reason Code
	}{
		"identity":   {change(func(r *Replay) { r.Key = sum("other") }), OutputIdentity},
		"binding":    {change(func(r *Replay) { r.Binding = sum("other") }), OutputBinding},
		"input":      {change(func(r *Replay) { r.Unreadable = true }), OutputInput},
		"missing":    {change(func(r *Replay) { r.Calls = r.Calls[1:] }), OutputCardinality},
		"noOutput":   {change(func(r *Replay) { r.Outputs = r.Outputs[:1] }), OutputCardinality},
		"twice":      {change(func(r *Replay) { r.Calls = append(r.Calls, r.Calls[0]) }), OutputCardinality},
		"twiceOut":   {change(func(r *Replay) { r.Outputs = append(r.Outputs, r.Outputs[0]) }), OutputCardinality},
		"otherCall":  {change(func(r *Replay) { r.Calls[1].ID = one.ID[:len(one.ID)-1] + "9" }), OutputCall},
		"changed":    {change(func(r *Replay) { r.Calls[1].Digest = sum("changed") }), OutputCall},
		"value":      {change(func(r *Replay) { r.Outputs[1].Unreadable = true }), OutputValue},
		"noDigest":   {change(func(r *Replay) { r.Outputs[1].Digest = "" }), OutputValue},
		"earlier":    {change(func(r *Replay) { r.Outputs[0].Digest = sum("rewritten") }), OutputReplay},
		"callBefore": {change(func(r *Replay) { r.Calls[0].Digest, r.Outputs[1].Unreadable = sum("c"), true }), OutputCall},
	} {
		next, reply := route.Output(id, test.replay)
		if reply != (Reply{Code: ContinuationInvalid, Reason: test.reason}) {
			t.Error(name, reply)
		}
		if pending, ok := next.Pending(id); !ok || pending != two.ID {
			t.Error(name, "lost the pending call")
		}
	}
	// The host's own history is not this turn's.
	foreign := change(func(r *Replay) {
		r.Calls = append(r.Calls, Echo{ID: "call_of_the_host"})
	})
	// Drain lets an issued call be answered.
	accepted, reply := route.Drain().Output(id, foreign)
	if reply.Round <= route.turns[id].round || reply != (Reply{CallID: two.ID, Round: reply.Round}) {
		t.Fatal(reply)
	}
	if _, again := accepted.Output(id, good); again.Reason != OutputState {
		t.Fatal("accepted twice", again)
	}
}

func TestAPageThatEndedLetsItsPendingCallBeAnswered(t *testing.T) {
	route, id, _ := runningTurn(t, "t", "a")
	route, call := called(t, route, id, first16)
	route, settlement := route.Settle(id, Page{State: PageUnknown, Code: "CHATGPT_TASK_TIMEOUT"})
	if settlement.Host != HostWaiting || route.Active() != 1 || route.Held("t") {
		t.Fatal(settlement)
	}
	next, reply := route.Output(id, replayOf(call))
	want := Settlement{Host: HostFailed, Code: "CHATGPT_TASK_TIMEOUT"}
	if reply.Settlement != want || next.Active() != 0 {
		t.Fatal(reply)
	}
}
