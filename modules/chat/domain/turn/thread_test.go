package turn

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"reflect"
	"slices"
	"testing"
	"time"
)

func TestASummaryAndATurnExcludeEachOther(t *testing.T) {
	summarizing, summary, code := Route{}.Summarize("t")
	if code != "" || summary == 0 || !summarizing.Held("t") {
		t.Fatal(code)
	}
	if _, _, code := summarizing.Summarize("t"); code != SummaryBusy {
		t.Fatal(code)
	}
	if _, _, code := summarizing.Summarize("u"); code != "" {
		t.Fatal(code)
	}
	if free := summarizing.Summarized("t", summary); free.Held("t") || !summarizing.Held("t") {
		t.Fatal("release")
	}
	reserved, _ := receive(t, Route{}, "t", "a")
	admitted, _ := admittedTurn(t, Route{}, "t", "a")
	running, _, _ := runningTurn(t, "t", "a")
	for name, route := range map[string]Route{"reserved": reserved, "admitted": admitted, "running": running} {
		if _, _, code := route.Summarize("t"); code != SummaryBusy {
			t.Error(name, code)
		}
	}
}

func TestTheEndOfAnEarlierSummaryReleasesNothing(t *testing.T) {
	route, first, _ := Route{}.Summarize("t")
	route = route.Summarized("t", first)
	route, second, _ := route.Summarize("t")
	if second <= first || !route.Summarized("t", first).Held("t") || !route.Summarized("t", 0).Held("t") {
		t.Fatal(first, second)
	}
	if route.Summarized("t", second).Held("t") {
		t.Fatal("kept")
	}
}

// question is something the Route asked of the outside: an answer to it may
// come late, more than once or never. Two answers to one question (an admitted
// and a refused task) share its name.
type question struct {
	name, kind string
	answer     func(*walk)
}

// snapshot copies everything a transition could change in place: both maps and
// every call list. Comparing with it is what a printed Route would show, at a
// small part of the cost under the race detector.
func snapshot(r Route) Route {
	r.turns, r.threads = maps.Clone(r.turns), maps.Clone(r.threads)
	for id, e := range r.turns {
		e.calls = slices.Clone(e.calls)
		r.turns[id] = e
	}
	return r
}

// unchanged compares every field by name, not by reflection, which the race
// detector makes slow. TestTheComparisonOfRoutesNamesEveryField keeps it whole.
func unchanged(a, b Route) bool {
	return a.last == b.last && a.asked == b.asked && a.drained == b.drained &&
		maps.Equal(a.threads, b.threads) && maps.EqualFunc(a.turns, b.turns, sameEntry)
}

func sameEntry(a, b entry) bool {
	return a.thread == b.thread && a.key == b.key && a.binding == b.binding && a.stage == b.stage &&
		a.open == b.open && a.deadline == b.deadline && a.epoch == b.epoch && a.round == b.round &&
		a.grant == b.grant && a.send == b.send && a.delivered == b.delivered && a.answered == b.answered &&
		a.broken == b.broken && a.pending == b.pending && a.verdict == b.verdict && a.code == b.code &&
		slices.Equal(a.calls, b.calls)
}

func TestTheComparisonOfRoutesNamesEveryField(t *testing.T) {
	for value, want := range map[any]int{new(Route): 5, new(entry): 17} {
		if got := reflect.TypeOf(value).Elem().NumField(); got != want {
			t.Errorf("%T has %d fields, unchanged compares %d", value, got, want)
		}
	}
}

// walk drives a Route with random events and late and repeated answers, and
// keeps its own account of what must stay true. Every transition is checked
// against a snapshot of its input.
type walk struct {
	t        *testing.T
	random   *rand.Rand
	route    Route
	now      time.Time
	ids      []ID
	asked    []question
	answered map[string]bool
	// sent: a grant may have led to a Send, so no other may follow. left: the
	// page reported that one did or may have, so the record stays.
	sent, left map[ID]bool
	granted    GrantID
	reported   map[GrantID]bool
	// stops and unknown are the Stop out on a thread and the thread whose turn
	// has an unknown one, both until the next turn is numbered.
	stops   map[string]StopID
	unknown map[string]bool
	// clicked: the thread's turn had a Stop that may have clicked.
	clicked map[string]bool
	calls   map[ID][]Echo
	rounds  map[ID]RoundID
	epochs  map[string]uint64
	reached map[string]int
}

func (w *walk) take(next Route) Route {
	w.route = next
	return next
}

func (w *walk) ask(kind string, name any, answer func(*walk)) {
	w.asked = append(w.asked, question{name: fmt.Sprint(kind, " ", name), kind: kind, answer: answer})
}

// redelivered repeats an accepted delivery. After the host side ended it may
// still mark the stream broken, but the turn must settle exactly as before.
func (w *walk) redelivered(id ID, answer bool) {
	before := w.route
	next, _ := before.Deliver(id, answer)
	w.take(next)
	for _, state := range []PageState{PageUnknown, PageCompleted, PageNotSubmitted} {
		_, want := before.Settle(id, Page{State: state, Matches: true})
		_, got := next.Settle(id, Page{State: state, Matches: true})
		// The code goes to a host that still listens, and only then.
		if got != want {
			w.t.Fatal("a repeated delivery changed how the turn settles", id, state, want, got)
		}
	}
	w.reached["again deliver"]++
}

// deliver hands over one answer, old or new. Only its first delivery may count.
func (w *walk) deliver() {
	if len(w.asked) == 0 {
		return
	}
	// Mostly recent questions, which are the ones still open.
	n := len(w.asked) - 1 - w.random.IntN(min(len(w.asked), 6))
	if w.random.IntN(5) == 0 {
		n = w.random.IntN(len(w.asked))
	}
	q := w.asked[n]
	// A repeated delivery may still break the stream; redelivered checks it.
	if !w.answered[q.name] || q.kind == "deliver" {
		q.answer(w)
		w.answered[q.name] = true
		return
	}
	before := snapshot(w.route)
	q.answer(w)
	w.reached["again "+q.kind]++
	if !unchanged(w.route, before) {
		w.t.Fatal("a repeated answer had an effect", q.name)
	}
}

func (w *walk) admit(id ID, record Record) {
	w.ask("admit", id, func(w *walk) {
		next, step := w.route.Admit(id, record, w.now)
		w.take(next)
		w.released(id, step.Release)
	})
}

func (w *walk) refuse(id ID) {
	w.ask("admission", id, func(w *walk) {
		next, settlement := w.route.Refuse(id, "TASK_CAPACITY_REACHED")
		w.take(next)
		w.released(id, settlement.Release)
	})
}

func (w *walk) start(id ID) {
	w.ask("admission", id, func(w *walk) {
		next, _ := w.route.Start(id)
		w.take(next)
	})
}

func (w *walk) settle(id ID) {
	page := Page{State: PageState(w.random.IntN(3)), Matches: w.random.IntN(2) == 0}
	w.ask("settle", id, func(w *walk) {
		on := w.route.turns[id]
		next, settlement := w.route.Settle(id, page)
		w.take(next)
		w.released(id, settlement.Release)
		// Idle takes a checked completion or a proven non-submission.
		if settlement.Task == TaskIdle && !settlement.Acknowledge && !settlement.Release {
			w.t.Fatal("an unchecked result left the task idle", id)
		}
		w.wrote(on.thread, settlement.Task, false)
		if on.stage == started && page.State == PageUnknown {
			w.unfenced(on.thread)
		}
	})
}

func (w *walk) report(id ID, epoch uint64, grant GrantID) {
	outcome := Activation(1 + w.random.IntN(6))
	if w.random.IntN(2) == 0 {
		outcome = SendNothing
	}
	w.ask("report", grant, func(w *walk) {
		thread := w.route.turns[id].thread
		next, report := w.route.Report(id, epoch, grant, outcome)
		w.take(next)
		if !report.Accepted {
			return
		}
		if report.Code != "" {
			// The proof of a Stop is broken: the thread is as after an unknown one.
			w.unknown[thread] = true
			w.reached["broken proof"]++
		}
		if w.reported[grant] {
			w.t.Fatal("one grant was reported twice", grant)
		}
		w.reported[grant] = true
		unsent := outcome == SendNothing || outcome == SendDeclined || outcome == SendWithheld
		w.sent[id], w.left[id] = !unsent, !unsent
		// Declined and withheld close the grant for good.
		if outcome == SendDeclined || outcome == SendWithheld {
			w.sent[id] = true
		}
	})
}

func (w *walk) stop(thread string, request StopID) {
	evidence := []Stop{StopCancelled, StopUnknown, StopUnknown, StopChanged, StopUnbound, StopIdle}[w.random.IntN(6)]
	w.ask("stop", request, func(w *walk) {
		out := w.stops[thread] == request
		next, _, write := w.route.Stopped(thread, request, evidence)
		w.take(next)
		if write != TaskUntouched && !out {
			w.t.Fatal("an answer to no outstanding Stop wrote", thread, request)
		}
		if out {
			delete(w.stops, thread)
			// Anything but a refusal may have clicked.
			if evidence == StopCancelled || evidence == StopUnknown {
				w.clicked[thread] = true
			}
		}
		w.wrote(thread, write, out && evidence == StopCancelled)
		if write == TaskUnknown {
			w.unknown[thread] = true
			w.reached["stop unknown"]++
		}
	})
}

// wrote: unknown becomes cancelled only by the page's own proof.
func (w *walk) wrote(thread string, write Write, proof bool) {
	if !w.unknown[thread] {
		return
	}
	switch write {
	case TaskCancelled:
		if !proof {
			w.t.Fatal("an unknown Stop was cancelled without the page", thread)
		}
		delete(w.unknown, thread)
		w.reached["unknown proven"]++
	case TaskIdle:
		w.t.Fatal("an unknown Stop ended idle", thread)
	}
}

func (w *walk) cancel(thread string, epoch uint64) {
	before := w.route
	next, answer := before.Cancel(thread, epoch)
	w.take(next)
	w.reached[string(answer.Stop)]++
	current := epoch != 0 && epoch == before.Epoch(thread)
	if !current && (answer != (Cancellation{Stop: StopChanged}) || !unchanged(before, next)) {
		w.t.Fatal("a stale epoch had an effect", thread, epoch)
	}
	out := w.stops[thread]
	switch {
	case current && out != 0:
		if answer != (Cancellation{Stop: StopJoin, Request: out}) || !unchanged(before, next) {
			w.t.Fatal("a second Stop beside an outstanding one", thread, answer)
		}
	case answer.Stop == StopJoin:
		w.t.Fatal("joined no Stop", thread)
	case answer.Stop == StopAsk:
		if w.clicked[thread] {
			w.t.Fatal("a second click of one turn", thread)
		}
		w.stops[thread] = answer.Request
		w.stop(thread, answer.Request)
	}
	if current && w.clicked[thread] && answer.Stop == StopUnknown {
		w.reached["one click"]++
	}
	if w.unknown[thread] && answer.Stop == StopCancelled {
		w.t.Fatal("cancelled locally after an unknown Stop", thread)
	}
	w.wrote(thread, answer.Task, false)
}

func (w *walk) grant(id ID, epoch uint64) {
	on := w.route.turns[id]
	drained := w.route.drained
	next, permit, grant := w.route.Grant(id, epoch)
	w.take(next)
	if permit != Granted {
		return
	}
	if w.sent[id] {
		w.t.Fatal("a second Send after a possible one", id)
	}
	if w.stops[on.thread] != 0 || w.unknown[on.thread] {
		w.t.Fatal("granted beside an outstanding or unknown Stop", on.thread)
	}
	if epoch != next.Epoch(on.thread) || !on.open || drained || grant <= w.granted {
		w.t.Fatal("granted a stale, ended or drained turn, or an old number", grant)
	}
	// Until it is reported, the grant may have sent.
	w.granted, w.sent[id], w.left[id] = grant, true, true
	w.reached["granted"]++
	w.report(id, epoch, grant)
}

func (w *walk) receive(thread, name string) (Receipt, bool) {
	next, receipt := w.route.Receive(requestOf(thread, name))
	w.take(next)
	if receipt.Turn == 0 || receipt.Continuation {
		return receipt, false
	}
	w.ids = append(w.ids, receipt.Turn)
	w.rounds[receipt.Turn] = receipt.Round
	return receipt, true
}

// advance numbers a claimed turn and leaves the admission's answer to come.
func (w *walk) advance(id ID, thread string) bool {
	next, step := w.route.Advance(id)
	w.take(next)
	if step.Code != "" {
		return false
	}
	if step.Epoch <= w.epochs[thread] {
		w.t.Fatal("epoch did not increase", step.Epoch)
	}
	w.epochs[thread] = step.Epoch
	delete(w.stops, thread)
	delete(w.unknown, thread)
	delete(w.clicked, thread)
	return true
}

// begin starts a walk with pages already running, so that short walks still
// reach what only a running turn has: grants, calls, Stops and settlements.
func (w *walk) begin() {
	for n := range 2 + w.random.IntN(4) {
		thread := fmt.Sprint("t", n)
		receipt, fresh := w.receive(thread, fmt.Sprint("first", n))
		if !fresh {
			w.t.Fatal("no turn to begin with", receipt.Code)
		}
		id := receipt.Turn
		next, _ := w.route.Admit(id, RecordAdmitted, w.now)
		w.take(next)
		next, _ = w.route.Claim(id)
		w.take(next)
		w.advance(id, thread)
		next, _ = w.route.Start(id)
		w.take(next)
	}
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
	switch w.random.IntN(24) {
	case 0, 1:
		receipt, fresh := w.receive(thread, fmt.Sprint(w.random.IntN(40)))
		if fresh {
			w.admit(receipt.Turn, []Record{RecordAdmitted, RecordAdmitted, RecordAdmitted, RecordReplayed, RecordUnknown}[w.random.IntN(5)])
		}
		w.reached[string(receipt.Code)]++
	case 2, 3, 4, 5, 6, 7, 8:
		w.deliver()
	case 9, 10:
		// The service's own next step for the turn.
		switch {
		case on.stage == admitted:
			next, step := r.Claim(id)
			w.take(next)
			w.released(id, step.Release)
			if step.Code == "" && w.random.IntN(8) == 0 {
				w.refuse(id)
			}
		case on.stage == claimed && on.epoch == 0:
			if w.advance(id, on.thread) {
				if w.random.IntN(8) == 0 {
					w.refuse(id)
				}
				w.start(id)
			}
		default:
			next, _ := r.Abandon(id)
			w.take(next)
		}
	case 11, 12, 13:
		// A grant after a report that found nothing needs the same turn again.
		if running := w.running(); len(running) > 0 && w.random.IntN(3) > 0 {
			id = running[w.random.IntN(len(running))]
			epoch = w.route.turns[id].epoch
		}
		w.grant(id, epoch)
	case 14:
		digest := sum(entropy)
		next, issue := r.Call(id, entropy, digest)
		w.take(next)
		if issue.Code == "" {
			w.calls[id] = append(slices.Clip(w.calls[id]), Echo{ID: issue.CallID, Digest: digest})
			w.reached["called"]++
			replay := replayOf(w.calls[id]...)
			replay.Key, replay.Binding = on.key, on.binding
			w.ask("output", issue.CallID, func(w *walk) {
				next, reply := w.route.Output(id, replay)
				w.take(next)
				if reply.Code == "" {
					w.rounds[id] = reply.Round
					w.reached["answered"]++
				}
			})
		}
	case 15:
		answer := w.random.IntN(2) == 0
		next, code := r.Deliver(id, answer)
		w.take(next)
		if code == "" {
			w.ask("deliver", entropy, func(w *walk) { w.redelivered(id, answer) })
		}
	case 16:
		if w.random.IntN(3) == 0 {
			next, _ := r.Break(id)
			w.take(next)
		}
	case 17:
		round := w.rounds[id]
		w.ask("lost", fmt.Sprint(id, "/", round), func(w *walk) {
			next, ending := w.route.Lost(id, round)
			w.take(next)
			w.released(ending.Turn, ending.Release)
		})
	case 18:
		w.now = w.now.Add(time.Duration(w.random.IntN(30)) * time.Second)
		next, endings := r.Expire(w.now)
		w.take(next)
		for _, ending := range endings {
			w.released(ending.Turn, ending.Release)
		}
	case 19, 20, 21:
		// Cancels are mostly of turns that run on a page: only those can be
		// asked, and asked again.
		// One whose Stop is unknown goes first: it may still be proven.
		if running := w.running(); len(running) > 0 && w.random.IntN(3) > 0 {
			on = w.route.turns[running[w.random.IntN(len(running))]]
			for _, other := range running {
				if thread := w.route.turns[other].thread; w.unknown[thread] {
					on = w.route.turns[other]
					break
				}
			}
			epoch = w.route.Epoch(on.thread)
		}
		w.cancel(on.thread, epoch)
	case 22:
		if w.random.IntN(2) == 0 {
			next, summary, code := r.Summarize(thread)
			w.take(next)
			if code == "" {
				w.ask("summary", summary, func(w *walk) { w.take(w.route.Summarized(thread, summary)) })
			}
		}
	case 23:
		if on.stage == started {
			w.settle(id)
		}
	}
}

func (w *walk) running() (ids []ID) {
	for _, id := range slices.Sorted(maps.Keys(w.route.turns)) {
		if w.route.turns[id].stage == started {
			ids = append(ids, id)
		}
	}
	return ids
}

func (w *walk) released(id ID, release bool) {
	if release && w.left[id] {
		w.t.Fatal("released the record of a turn that may have sent", id)
	}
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
	w.reached["unfenced"]++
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
		if n > 1 || w.route.threads[thread].summary != 0 {
			w.t.Fatal("two owners of a thread", thread, n)
		}
	}
	for thread, epoch := range w.epochs {
		if w.route.Epoch(thread) != epoch {
			w.t.Fatal("epoch moved without a number being taken", thread)
		}
	}
}

const walks, steps = 40, 600

func TestRandomEventsKeepTheRules(t *testing.T) {
	reached := map[string]int{}
	for seed := range uint64(walks) {
		w := &walk{t: t, random: rand.New(rand.NewPCG(20261222, seed)), now: now, answered: map[string]bool{},
			sent: map[ID]bool{}, left: map[ID]bool{}, reported: map[GrantID]bool{}, stops: map[string]StopID{},
			unknown: map[string]bool{}, clicked: map[string]bool{}, calls: map[ID][]Echo{}, rounds: map[ID]RoundID{},
			epochs: map[string]uint64{}, reached: reached}
		w.begin()
		// The snapshot is taken again only after a step that changed something.
		before := snapshot(w.route)
		for n := range steps {
			input := w.route
			w.step()
			if !unchanged(input, before) {
				t.Fatalf("seed %d step %d changed its input", seed, n)
			}
			if !unchanged(w.route, before) {
				before = snapshot(w.route)
			}
			w.invariants()
			// Late in some walks, so that most of each runs undrained.
			if n == steps-steps/10 && seed%5 == 0 {
				w.take(w.route.Drain())
				before = snapshot(w.route)
			}
		}
	}
	// A walk that never gets somewhere proves nothing about it.
	for _, event := range []string{"", string(ProviderBusy), "granted", "called", "answered", "unfenced",
		string(StopAsk), string(StopJoin), string(StopCancelled), "stop unknown", "one click",
		"again admit", "again admission", "again settle", "again report", "again stop", "again output",
		"again deliver", "again lost", "again summary"} {
		if reached[event] < 10 {
			t.Error("the walk hardly reached", event, reached[event])
		}
	}
	t.Log(reached)
}
