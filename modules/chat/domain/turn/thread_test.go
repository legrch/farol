package turn

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"testing"
	"time"
)

func TestASummaryAndATurnExcludeEachOther(t *testing.T) {
	summarizing, code := Route{}.Summarize("t")
	if code != "" || !summarizing.Held("t") {
		t.Fatal(code)
	}
	if _, code := summarizing.Summarize("t"); code != SummaryBusy {
		t.Fatal(code)
	}
	if _, code := summarizing.Summarize("u"); code != "" {
		t.Fatal(code)
	}
	if free := summarizing.Summarized("t"); free.Held("t") || !summarizing.Held("t") {
		t.Fatal("release")
	}
	reserved, _ := receive(t, Route{}, "t", "a")
	admitted, _ := admittedTurn(t, Route{}, "t", "a")
	running, _, _ := runningTurn(t, "t", "a")
	for name, route := range map[string]Route{"reserved": reserved, "admitted": admitted, "running": running} {
		if _, code := route.Summarize("t"); code != SummaryBusy {
			t.Error(name, code)
		}
	}
}

// walk drives a Route with random events and keeps its own account of what must
// stay true. Every transition is checked against a print of its input.
type walk struct {
	t      *testing.T
	random *rand.Rand
	route  Route
	now    time.Time
	ids    []ID
	// sent: a grant may have led to a Send, so no other may follow. left: the
	// page reported that one did or may have, so the record stays.
	sent, left map[ID]bool
	calls      map[ID][]Echo
	epochs     map[string]uint64
	reached    map[string]int
}

func (w *walk) take(next Route) Route {
	w.route = next
	return next
}

func (w *walk) step() {
	thread := fmt.Sprint("t", w.random.IntN(12))
	var id ID
	// Mostly turns that are still there, now and then one that is gone.
	if live := slices.Sorted(maps.Keys(w.route.turns)); len(live) > 0 && w.random.IntN(10) > 0 {
		id = live[w.random.IntN(len(live))]
	} else if len(w.ids) > 0 {
		id = w.ids[w.random.IntN(len(w.ids))]
	}
	on := w.route.turns[id]
	epoch := w.route.Epoch(on.thread)
	if w.random.IntN(8) == 0 {
		epoch += uint64(w.random.IntN(3)) - 1
	}
	entropy := fmt.Sprintf("%016x", w.random.Uint64())
	r := w.route
	event := w.random.IntN(30)
	// Half of the events carry a turn one step on, so that walks get deep.
	if event >= 22 {
		event = map[stage]int{0: 0, reserved: 2, admitted: 3, claimed: 4, started: 6}[on.stage]
		if on.stage == claimed && on.epoch != 0 {
			event = 5
		}
	}
	switch event {
	case 0, 1:
		next, receipt := r.Receive(requestOf(thread, fmt.Sprint(w.random.IntN(40))))
		w.take(next)
		if receipt.Turn != 0 && !receipt.Continuation {
			w.ids = append(w.ids, receipt.Turn)
		}
		w.reached[string(receipt.Code)]++
	case 2:
		next, step := r.Admit(id, []Record{RecordAdmitted, RecordAdmitted, RecordAdmitted, RecordReplayed, RecordUnknown}[w.random.IntN(5)], w.now)
		w.take(next)
		w.released(id, step.Release)
	case 3:
		next, step := r.Claim(id)
		w.take(next)
		w.released(id, step.Release)
	case 4:
		next, step := r.Advance(id)
		w.take(next)
		if step.Code == "" {
			if step.Epoch <= w.epochs[on.thread] {
				w.t.Fatal("epoch did not increase", step.Epoch)
			}
			w.epochs[on.thread] = step.Epoch
		}
	case 5:
		next, _ := r.Start(id)
		w.take(next)
	case 6, 7:
		next, permit := r.Grant(id, epoch)
		w.take(next)
		if permit == Granted {
			if w.sent[id] {
				w.t.Fatal("a second Send after a possible one", id)
			}
			if epoch != r.Epoch(on.thread) || !on.open || r.drained {
				w.t.Fatal("granted a stale, ended or drained turn")
			}
			// Until it is reported, the grant may have sent. Settle may still
			// release it: a page that says nothing was submitted proves it.
			w.sent[id] = true
			w.reached["granted"]++
		}
	case 8:
		outcome := Activation(1 + w.random.IntN(6))
		next, accepted := r.Report(id, epoch, outcome)
		w.take(next)
		if accepted {
			unsent := outcome == SendNothing || outcome == SendDeclined || outcome == SendWithheld
			w.sent[id], w.left[id] = !unsent, !unsent
			// Declined and withheld close the grant for good.
			if outcome == SendDeclined || outcome == SendWithheld {
				w.sent[id] = true
			}
		}
	case 9:
		digest := sum(entropy)
		next, issue := r.Call(id, entropy, digest)
		w.take(next)
		if issue.Code == "" {
			w.calls[id] = append(slices.Clip(w.calls[id]), Echo{ID: issue.CallID, Digest: digest})
			w.reached["called"]++
		}
	case 10:
		replay := replayOf(w.calls[id]...)
		replay.Key, replay.Binding = on.key, on.binding
		next, reply := r.Output(id, replay)
		w.take(next)
		if reply.Code == "" {
			w.reached["answered"]++
		}
	case 11:
		next, _ := r.Deliver(id, w.random.IntN(2) == 0)
		w.take(next)
	case 12:
		if w.random.IntN(3) == 0 {
			next, _ := r.Break(id)
			w.take(next)
		}
	case 13, 14:
		page := Page{State: PageState(w.random.IntN(3)), Matches: w.random.IntN(2) == 0}
		next, settlement := r.Settle(id, page)
		w.take(next)
		w.released(id, settlement.Release)
		if on.stage == started && page.State == PageUnknown {
			w.unfenced(on.thread)
		}
	case 15:
		if w.random.IntN(2) == 0 {
			next, ending := r.End(id, Cause(1+w.random.IntN(3)))
			w.take(next)
			w.released(id, ending.Release)
		}
	case 16:
		w.now = w.now.Add(time.Duration(w.random.IntN(30)) * time.Second)
		next, endings := r.Expire(w.now)
		w.take(next)
		for _, ending := range endings {
			w.released(ending.Turn, ending.Release)
		}
	case 17, 18:
		next, answer, write := r.Cancel(on.thread, epoch)
		w.take(next)
		w.fenced(on.thread, epoch, r, next, write)
		w.reached[string(answer)]++
	case 19:
		evidence := []Stop{StopCancelled, StopUnknown, StopChanged, StopUnbound, StopIdle}[w.random.IntN(5)]
		next, _, write := r.Stopped(on.thread, epoch, evidence)
		w.take(next)
		w.fenced(on.thread, epoch, r, next, write)
	case 20:
		if w.random.IntN(2) == 0 {
			next, _ := r.Summarize(thread)
			w.take(next)
		} else {
			w.take(r.Summarized(thread))
		}
	case 21:
		if w.random.IntN(2) == 0 {
			next, step := r.Refuse(id, "TASK_CAPACITY_REACHED")
			w.take(next)
			w.released(id, step.Release)
		} else {
			next, _ := r.Abandon(id)
			w.take(next)
		}
	}
}

func (w *walk) released(id ID, release bool) {
	if release && w.left[id] {
		w.t.Fatal("released the record of a turn that may have sent", id)
	}
}

// fenced: a Cancel or its evidence for another epoch writes and changes nothing.
func (w *walk) fenced(thread string, epoch uint64, before, after Route, write Write) {
	if epoch != 0 && epoch == before.Epoch(thread) {
		return
	}
	if write != TaskUntouched || fmt.Sprint(before) != fmt.Sprint(after) {
		w.t.Fatal("a stale epoch had an effect", thread, epoch)
	}
	w.reached["stale"]++
}

// unfenced: after an unknown end the thread takes its next turn. The probe runs
// on a copy, which the walk never sees.
func (w *walk) unfenced(thread string) {
	if w.route.drained || w.route.Active() >= Limit {
		return
	}
	probe, id := receive(w.t, w.route, thread, fmt.Sprint("probe", w.random.Uint64()))
	probe, _ = probe.Admit(id, RecordAdmitted, w.now)
	if _, step := probe.Claim(id); step.Code != "" {
		w.t.Fatal("an unknown turn fenced the next one", thread, step.Code)
	}
	w.reached["unknown"]++
}

func (w *walk) invariants() {
	open, current := 0, map[string]int{}
	for _, e := range w.route.turns {
		if e.open {
			open++
		}
		if e.running() {
			current[e.thread]++
		}
	}
	if open > 8 || open != w.route.Active() {
		w.t.Fatal("slots", open)
	}
	for thread, n := range current {
		if n > 1 || w.route.threads[thread].summary {
			w.t.Fatal("two owners of a thread", thread, n)
		}
	}
	for thread, epoch := range w.epochs {
		if w.route.Epoch(thread) != epoch {
			w.t.Fatal("epoch moved without a number being taken", thread)
		}
	}
}

func TestRandomEventsKeepTheRules(t *testing.T) {
	reached := map[string]int{}
	for seed := range uint64(60) {
		w := &walk{t: t, random: rand.New(rand.NewPCG(20261222, seed)), now: now, sent: map[ID]bool{}, left: map[ID]bool{},
			calls: map[ID][]Echo{}, epochs: map[string]uint64{}, reached: reached}
		for n := range 1500 {
			input := w.route
			before := fmt.Sprint(input)
			w.step()
			if fmt.Sprint(input) != before {
				t.Fatalf("seed %d step %d changed its input", seed, n)
			}
			w.invariants()
			// Late in some walks, so that most of each runs undrained.
			if n == 1400 && seed%5 == 0 {
				w.take(w.route.Drain())
			}
		}
	}
	// A walk that never gets somewhere proves nothing about it.
	for _, event := range []string{"", string(ProviderBusy), "granted", "called", "answered", "unknown", "stale",
		string(StopAsk), string(StopCancelled)} {
		if reached[event] < 20 {
			t.Error("the walk hardly reached", event, reached[event])
		}
	}
	t.Log(reached)
}
