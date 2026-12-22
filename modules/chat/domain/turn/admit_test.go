package turn

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

var now = time.Unix(1_700_000_000, 0)

func requestOf(thread, name string) Request {
	return Request{Thread: thread, Key: key(thread, name), Binding: sum("binding|" + key(thread, name))}
}

func receive(t *testing.T, route Route, thread, name string) (Route, ID) {
	t.Helper()
	next, receipt := route.Receive(requestOf(thread, name))
	if receipt.Code != "" || receipt.Continuation {
		t.Fatalf("receive %s: %+v", name, receipt)
	}
	return next, receipt.Turn
}

func admittedTurn(t *testing.T, route Route, thread, name string) (Route, ID) {
	t.Helper()
	route, id := receive(t, route, thread, name)
	route, step := route.Admit(id, RecordAdmitted, now)
	if step != (Step{}) {
		t.Fatalf("admit %s: %+v", name, step)
	}
	return route, id
}

func startedTurn(t *testing.T, route Route, thread, name string) (Route, ID, uint64) {
	t.Helper()
	route, id := admittedTurn(t, route, thread, name)
	route, step := route.Claim(id)
	if step.Code != "" {
		t.Fatalf("claim %s: %+v", name, step)
	}
	route, numbered := route.Advance(id)
	route, step = route.Start(id)
	if numbered.Code != "" || step.Code != "" {
		t.Fatalf("start %s: %+v %+v", name, numbered, step)
	}
	return route, id, numbered.Epoch
}

func runningTurn(t *testing.T, thread, name string) (Route, ID, uint64) {
	t.Helper()
	return startedTurn(t, Route{}, thread, name)
}

// The one intended difference from today: ten requests that arrive before any
// record is answered pass the TypeScript limit (a known defect); here the check
// takes the slot.
func TestRequestsAtOnceCannotPassTheLimit(t *testing.T) {
	var route Route
	codes := map[Code]int{}
	for n := range 10 {
		next, receipt := route.Receive(requestOf(fmt.Sprint("t", n), "a"))
		route = next
		codes[receipt.Code]++
	}
	if route.Active() != Limit || codes[""] != 8 || codes[ProviderBusy] != 2 {
		t.Fatal(route.Active(), codes)
	}
}

func TestARepeatDuringAdmissionIsAnsweredByTheRecord(t *testing.T) {
	var route Route
	route, first := receive(t, route, "t", "a")
	route, second := receive(t, route, "t", "a")
	route, _ = route.Admit(first, RecordAdmitted, now)
	_, step := route.Admit(second, RecordReplayed, now)
	if step.Code != AlreadySubmitted || step.Release {
		t.Fatal(step)
	}
}

func TestRecordAnswers(t *testing.T) {
	route, id := receive(t, Route{}, "t", "a")
	for answer, code := range map[Record]Code{
		RecordUnavailable: JournalUnavailable, RecordReplayed: AlreadySubmitted,
		RecordConflict: IntentConflict, RecordUnknown: StateUnknown, Record(0): StateUnknown,
	} {
		next, step := route.Admit(id, answer, now)
		if step != (Step{Code: code}) || next.Active() != 0 || next.Held("t") {
			t.Fatal(answer, step)
		}
	}
	// Admitted after the provider drained: nothing was sent, so it is released.
	if next, step := route.Drain().Admit(id, RecordAdmitted, now); step != (Step{Code: ProviderClosed, Release: true}) || next.Held("t") {
		t.Fatal(step)
	}
	closed, endings := route.Close()
	if len(endings) != 1 || endings[0].Release || closed.Active() != 0 || !closed.Held("t") {
		t.Fatal("a closed reservation waits for its record", endings)
	}
	if next, step := closed.Admit(id, RecordAdmitted, now); step != (Step{Code: ProviderClosed, Release: true}) || next.Held("t") {
		t.Fatal(step)
	}
	admitted, _ := route.Admit(id, RecordAdmitted, now)
	if _, step := admitted.Admit(id, RecordAdmitted, now); step != (Step{Code: TurnState}) {
		t.Fatal("answered twice", step)
	}
}

func TestAbandonFreesTheHeldRequest(t *testing.T) {
	route, id := receive(t, Route{}, "t", "a")
	next, code := route.Abandon(id)
	if code != "" || next.Active() != 0 || next.Held("t") || !route.Held("t") {
		t.Fatal(code)
	}
	admitted, _ := route.Admit(id, RecordAdmitted, now)
	if _, code := admitted.Abandon(id); code != TurnState {
		t.Fatal("abandoned an admitted turn", code)
	}
}

func TestReceiveRefusals(t *testing.T) {
	var zero Route
	for _, request := range []Request{
		{Thread: "t", Key: "short", Binding: sum("b")},
		{Thread: "t", Key: sum("k"), Binding: ""},
		{Key: sum("k"), Binding: sum("b")},
	} {
		if _, receipt := zero.Receive(request); receipt.Code != TurnState {
			t.Fatal(receipt)
		}
	}
	if _, receipt := zero.Drain().Receive(requestOf("t", "a")); receipt.Code != ProviderClosed {
		t.Fatal(receipt)
	}
	stale := requestOf("t", "a")
	stale.Mentions = []Mention{{ID: callPrefix + stale.Key[:16] + strings.Repeat("0", 16), Call: true}}
	if _, receipt := zero.Receive(stale); receipt.Code != ContinuationMissing {
		t.Fatal(receipt)
	}
	// Another tag, another shape and another kind of item are the host's own.
	for _, mention := range []Mention{
		{ID: callPrefix + strings.Repeat("0", 32), Call: true},
		{ID: callPrefix + stale.Key[:16] + strings.Repeat("G", 16), Call: true},
		{ID: stale.Mentions[0].ID},
	} {
		request := requestOf("t", "a")
		request.Mentions = []Mention{mention}
		if _, receipt := zero.Receive(request); receipt.Code != "" || receipt.Continuation {
			t.Fatal(mention, receipt)
		}
	}
}
