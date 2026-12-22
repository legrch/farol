package route

// Replays the turns and settle cells of tests/fixtures/route-turn-cases.json
// through the Service, with scripted ports. The harness is the one of
// domain/turn: it stands in for the adapter, so HTTP statuses, stream numbering,
// text comparison, the host's connection and the page are its own. The grant
// rows are pure and stay in domain/turn. The record store here is a stand-in
// too, and answers a failed sync as the real one does, with unknown.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/modules/chat/app/ports/peer"
	"github.com/legrch/farol/modules/chat/app/ports/repo"
	"github.com/legrch/farol/modules/chat/domain/turn"
	"github.com/legrch/farol/modules/chat/infra/repos/admission"
)

type tableStep struct {
	Do      string         `json:"do"`
	Turn    string         `json:"turn"`
	Thread  string         `json:"thread"`
	Tools   bool           `json:"tools"`
	Text    string         `json:"text"`
	Channel string         `json:"channel"`
	Call    string         `json:"call"`
	Alter   string         `json:"alter"`
	Page    string         `json:"page"`
	Ms      int            `json:"ms"`
	Code    turn.Code      `json:"code"`
	As      string         `json:"as"`
	Of      string         `json:"of"`
	Result  turn.Stop      `json:"result"`
	Expect  map[string]any `json:"expect"`
}

type tableFile struct {
	Turns []struct {
		Name   string      `json:"name"`
		Events []tableStep `json:"events"`
	}
	Settle struct {
		Note    string    `json:"note"`
		Start   tableStep `json:"start"`
		Streams map[string]struct {
			Tools      bool        `json:"tools"`
			Events     []tableStep `json:"events"`
			FinalText  string      `json:"finalText"`
			BeforeHear []tableStep `json:"beforeHear"`
		} `json:"streams"`
		Cancels map[string]struct {
			BeforeEnd []tableStep `json:"beforeEnd"`
			AfterEnd  []tableStep `json:"afterEnd"`
		} `json:"cancels"`
		Rows []struct {
			Page       string              `json:"page"`
			Stream     string              `json:"stream"`
			Host       string              `json:"host"`
			Record     string              `json:"record"`
			Checkpoint string              `json:"checkpoint"`
			Task       map[string][]string `json:"task"`
			Known      string              `json:"known"`
		} `json:"rows"`
	}
}

func table(t *testing.T) tableFile {
	t.Helper()
	raw, err := os.ReadFile("../../../../../tests/fixtures/route-turn-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	// strict refuses a field the harness would otherwise drop without a word.
	strict := func(raw []byte, into any) {
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(into); err != nil {
			t.Fatal(err)
		}
	}
	var sections map[string]json.RawMessage
	strict(raw, &sections)
	var table tableFile
	strict(sections["turns"], &table.Turns)
	strict(sections["settle"], &table.Settle)
	if len(table.Turns) == 0 || len(table.Settle.Rows) == 0 {
		t.Fatal("the table is empty")
	}
	// Where this owner differs on purpose; domain/turn holds the list to the
	// table and this replay does the same.
	list, err := os.ReadFile("../../../../../tests/fixtures/route-turn-stricter.json")
	if err != nil {
		t.Fatal(err)
	}
	var stricter struct {
		Note   string `json:"note"`
		Settle struct {
			Reason string `json:"reason"`
			Rows   []struct {
				Page   string              `json:"page"`
				Stream string              `json:"stream"`
				Was    map[string][]string `json:"was"`
				Now    map[string][]string `json:"now"`
			} `json:"rows"`
		} `json:"settle"`
		Turns []struct {
			Name   string         `json:"name"`
			Event  int            `json:"event"`
			Reason string         `json:"reason"`
			Was    map[string]any `json:"was"`
			Now    map[string]any `json:"now"`
		} `json:"turns"`
	}
	strict(list, &stricter)
	for _, entry := range stricter.Settle.Rows {
		found := false
		for n, row := range table.Settle.Rows {
			if row.Page != entry.Page || row.Stream != entry.Stream {
				continue
			}
			found = true
			for cancel, was := range entry.Was {
				if !slices.Equal(row.Task[cancel], was) || slices.Equal(was, entry.Now[cancel]) {
					t.Fatal("stale difference", entry.Page, entry.Stream, cancel)
				}
				table.Settle.Rows[n].Task[cancel] = entry.Now[cancel]
			}
		}
		if !found {
			t.Fatal("no such row", entry.Page, entry.Stream)
		}
	}
	for _, entry := range stricter.Turns {
		found := false
		for _, turns := range table.Turns {
			if turns.Name != entry.Name || entry.Event >= len(turns.Events) {
				continue
			}
			step := &turns.Events[entry.Event]
			if !reflect.DeepEqual(step.Expect, entry.Was) || reflect.DeepEqual(entry.Was, entry.Now) {
				t.Fatal("stale difference", entry.Name, entry.Event)
			}
			step.Expect, found = entry.Now, true
		}
		if !found {
			t.Fatal("no such event", entry.Name, entry.Event)
		}
	}
	return table
}

var tablePages = map[string]turn.Page{
	"completed":            {State: turn.PageCompleted},
	"outcome_unknown":      {State: turn.PageUnknown, Code: "CHATGPT_TASK_TIMEOUT"},
	"failed_before_submit": {State: turn.PageNotSubmitted, Code: "CHATGPT_SUBMIT_UNAVAILABLE"},
	"not_authenticated":    {State: turn.PageNotSubmitted, Code: "CHATGPT_SIGN_IN_REQUIRED"},
	"fails":                {State: turn.PageUnknown, Code: "CHATGPT_TASK_ERROR"},
}

type issuedCall struct{ name, id string }

type hostTurn struct {
	name, thread, key string
	id                turn.ID
	round             turn.RoundID
	page, text, mode  string
	tools, lost       bool
	heard             string
	calls             []issuedCall
	answered          int
	epoch             uint64
	grant             turn.GrantID
}

// cancellation is one Cancel of the table: done when the Service answered it,
// reply to the page that was asked for it.
type cancellation struct {
	thread string
	done   chan turn.Stop
	reply  chan turn.Stop
}

type replayed struct {
	t            *testing.T
	w            *world
	turns        map[string]*hostTurn
	threads      []string
	cancels      map[string]cancellation
	asked        chan chan turn.Stop
	acknowledged []string
	toolRefusals map[string]string
	before       map[string]any
	refusal      turn.Code
	holding      bool
	failSync     bool
	synced       []string
	parked       *hostTurn
}

func newReplayed(t *testing.T) *replayed {
	r := &replayed{t: t, w: newWorld(t), turns: map[string]*hostTurn{}, cancels: map[string]cancellation{},
		asked: make(chan chan turn.Stop, 8), acknowledged: []string{}, toolRefusals: map[string]string{}, before: map[string]any{}}
	r.w.page.stop = func(ctx context.Context, _ string, _ uint64) turn.Stop {
		reply := make(chan turn.Stop)
		r.asked <- reply
		select {
		case value := <-reply:
			return value
		case <-ctx.Done():
			return turn.StopUnknown
		}
	}
	r.w.host.told = r.end
	r.w.host.ack = func(id turn.ID) { r.acknowledged = append(r.acknowledged, r.byID(id).name) }
	return r
}

func refused(code error) map[string]any {
	http := 409
	if code == turn.ProviderBusy || code == turn.JournalUnavailable {
		http = 503
	}
	return map[string]any{"http": http, "code": code}
}

func (r *replayed) byID(id turn.ID) *hostTurn {
	for _, held := range r.turns {
		if held.id == id {
			return held
		}
	}
	r.t.Fatalf("no turn %d", id)
	return nil
}

func (r *replayed) send(step tableStep) any {
	held := &hostTurn{name: step.Turn, thread: step.Thread, key: keyOf(step.Thread, step.Turn), page: "not started", tools: step.Tools}
	receipt, err := r.w.service.Receive(ctx, ReceiveCommand{requestOf(step.Thread, step.Turn)})
	if !slices.Contains(r.threads, held.thread) {
		r.threads = append(r.threads, held.thread)
	}
	// A repeat of a turn that reached its page keeps that turn.
	if known := r.turns[held.name]; known == nil || known.page == "not started" {
		r.turns[held.name] = held
	}
	r.synced = []string{}
	if err != nil {
		return refused(err)
	}
	held.id, held.round, r.parked = receipt.Turn, receipt.Round, held
	if r.holding {
		return nil
	}
	return r.admit()
}

// admit runs the steps the adapter asks for between the record and the page.
func (r *replayed) admit() any {
	held := r.parked
	r.parked = nil
	switch {
	case r.w.records.has(held.key):
	case r.failSync:
		// What was written stays.
		r.w.records.kept[held.key], r.failSync = intent, false
		r.w.records.forced, r.w.records.admit = true, repo.TurnUnknown
	case len(r.synced) == 0:
		r.synced = []string{"file", "directory"}
	}
	_, err := r.w.service.Admit(ctx, AdmitCommand{held.id, intent})
	r.w.records.forced = false
	if err != nil {
		return refused(err)
	}
	atAdmission := slices.Clone(r.synced)
	if _, err := r.w.service.Begin(ctx, BeginCommand{held.id}); err != nil {
		return map[string]any{"failed": err}
	}
	if r.refusal != "" {
		result, err := r.w.service.Refuse(ctx, RefuseCommand{held.id, r.refusal})
		if err != nil {
			r.t.Fatal(err)
		}
		r.refusal = ""
		r.hear(held, result.Host, result.Code)
		return map[string]any{"failed": result.Code}
	}
	launched, err := r.w.service.Start(ctx, StartCommand{held.id})
	if err != nil {
		r.t.Fatal(err)
	}
	// Today's Route B page sends without asking.
	granted := r.w.grant(running{id: held.id, epoch: launched.Epoch})
	if granted.Permit != turn.Granted {
		r.t.Fatal("grant", granted.Permit)
	}
	held.page, held.epoch, held.grant = "running", launched.Epoch, granted.Grant
	r.before[held.name] = map[string]any{"syncedAtAdmission": atAdmission, "syncedAtPage": slices.Clone(r.synced)}
	return map[string]any{"page": "started"}
}

func (r *replayed) hear(held *hostTurn, host turn.Host, code turn.Code) {
	switch host {
	case turn.HostCompleted:
		held.heard = "completed"
	case turn.HostFailed:
		held.heard = "failed:" + string(code)
	}
}

func (r *replayed) end(ending turn.Ending) {
	held := r.byID(ending.Turn)
	for _, call := range held.calls {
		if call.id == ending.Call {
			r.toolRefusals[call.name] = string(ending.Code)
		}
	}
	held.heard = "failed:" + string(ending.Code)
}

func (r *replayed) lose(held *hostTurn) {
	lost, err := r.w.service.Lost(ctx, LostCommand{held.id, held.round})
	if err != nil {
		r.t.Fatal(err)
	}
	if lost.Ended {
		r.end(turn.Ending{Turn: held.id, Code: lost.Code, Call: lost.Call})
	}
}

func (r *replayed) output(held *hostTurn, mode, channel, text string) any {
	if held.mode != "" && held.mode != mode {
		r.w.service.Break(ctx, BreakCommand{held.id})
		return map[string]any{"refused": turn.StreamInvalid}
	}
	held.mode = mode
	if _, err := r.w.service.Deliver(ctx, DeliverCommand{held.id, channel == "answer"}); err != nil {
		return map[string]any{"refused": err}
	}
	if mode == "item" && channel == "answer" && held.text != "" {
		held.text += "\n\n"
	}
	if channel == "answer" {
		held.text += text
	}
	if held.lost {
		if mode == "item" {
			r.lose(held)
		}
		return map[string]any{"refused": turn.HostLost}
	}
	return map[string]any{"accepted": true}
}

func (r *replayed) tool(held *hostTurn, name string) any {
	if !held.tools {
		r.t.Fatal("a tool on a turn that offers none")
	}
	issued, err := r.w.call(running{id: held.id}, name)
	if err != nil {
		r.toolRefusals[name] = err.Error()
		return map[string]any{"refused": err}
	}
	held.calls = append(held.calls, issuedCall{name, issued.CallID})
	if held.lost {
		r.lose(held)
		return map[string]any{"refused": turn.HostLost}
	}
	held.heard = "tool"
	// The response ends with the function call.
	r.w.service.Finish(ctx, FinishCommand{held.id, held.round})
	return map[string]any{"issued": true}
}

func (r *replayed) resume(held *hostTurn, alter string) any {
	var calls, outputs []turn.Echo
	for _, call := range held.calls {
		calls = append(calls, turn.Echo{ID: call.id, Digest: sum("call|" + call.name)})
		outputs = append(outputs, turn.Echo{ID: call.id, Digest: sum("out-" + call.name)})
	}
	other := func(id string) string {
		last := "0"
		if strings.HasSuffix(id, "0") {
			last = "1"
		}
		return id[:len(id)-1] + last
	}
	identity := held.key
	switch alter {
	case "":
	case "earlierRound":
		calls, outputs = calls[:1], outputs[:1]
	case "callId":
		calls[0].ID, outputs[0].ID = other(calls[0].ID), other(outputs[0].ID)
	case "outputCallId":
		outputs[0].ID = other(outputs[0].ID)
	case "identity":
		identity = keyOf(held.thread, held.name+"-other")
	default:
		r.t.Fatalf("unknown alter %q", alter)
	}
	binding := sum("binding|" + identity)
	var mentions []turn.Mention
	for _, echo := range append(slices.Clone(calls), outputs...) {
		mentions = append(mentions, turn.Mention{ID: echo.ID, Call: true})
	}
	receipt, err := r.w.service.Receive(ctx, ReceiveCommand{turn.Request{Thread: held.thread, Key: identity, Binding: binding, Mentions: mentions}})
	if err != nil {
		return refused(err)
	}
	if !receipt.Continuation {
		r.t.Fatal("a continuation was taken for a new turn")
	}
	reply, err := r.w.service.Output(ctx, OutputCommand{receipt.Turn,
		turn.Replay{Key: identity, Binding: binding, Calls: calls, Outputs: outputs}})
	if err != nil {
		answer := refused(err)
		answer["why"] = reply.Reason
		return answer
	}
	held.round, held.lost, held.heard = reply.Round, false, ""
	r.hear(held, reply.Host, reply.Code)
	name := held.calls[held.answered].name
	if held.calls[held.answered].id != reply.CallID {
		r.t.Fatalf("the output went to %s", reply.CallID)
	}
	held.answered++
	return map[string]any{"round": "open", "toolOutput": "out-" + name}
}

func (r *replayed) startCancel(thread, as string) {
	state, _ := r.w.service.Inspect(ctx, InspectQuery{thread})
	// A Cancel that joins one already out is asked no page of its own.
	r.w.gate.Lock()
	_, probe := r.w.service.route.Cancel(thread, state.Epoch)
	r.w.gate.Unlock()
	one := cancellation{thread: thread, done: make(chan turn.Stop, 1)}
	for _, other := range r.cancels {
		if probe.Stop == turn.StopJoin && other.thread == thread {
			one.reply = other.reply
		}
	}
	go func() {
		result, _ := r.w.service.Cancel(ctx, CancelCommand{thread, state.Epoch})
		one.done <- result.Stop
	}()
	if probe.Stop == turn.StopAsk {
		one.reply = got(r.t, r.asked)
	}
	r.cancels[as] = one
}

func (r *replayed) finishCancel(as string, result turn.Stop) any {
	one := r.cancels[as]
	writes := func() int {
		r.w.tasks.mu.Lock()
		defer r.w.tasks.mu.Unlock()
		return len(r.w.tasks.writes[one.thread])
	}
	before := writes()
	select {
	case one.reply <- result:
	default:
		// The page was not asked, or has answered: nothing is out.
		if one.reply != nil {
			select {
			case one.reply <- result:
			case <-time.After(time.Second):
			}
		}
	}
	got(r.t, one.done)
	return map[string]any{"written": writes() > before}
}

func (r *replayed) check(expected map[string]any) map[string]any {
	actual := map[string]any{}
	names := func(field string) []string {
		var found []string
		for name := range expected[field].(map[string]any) {
			found = append(found, name)
		}
		return found
	}
	for field := range expected {
		switch field {
		case "activeTurns":
			actual[field] = r.w.active()
		case "held":
			held := []string{}
			for _, thread := range r.threads {
				if state, _ := r.w.service.Inspect(ctx, InspectQuery{thread}); state.Held {
					held = append(held, thread)
				}
			}
			actual[field] = held
		case "task":
			value := map[string]any{}
			for _, thread := range names(field) {
				value[thread] = append([]string{}, r.w.tasks.writes[thread]...)
			}
			actual[field] = value
		case "record", "pages":
			value := map[string]any{}
			for _, name := range names(field) {
				held := r.turns[name]
				switch {
				case field == "pages":
					value[name] = held.page
				case r.w.records.has(held.key):
					value[name] = "kept"
				default:
					value[name] = "absent"
				}
			}
			actual[field] = value
		case "acknowledged":
			actual[field] = r.acknowledged
		case "toolRefusals":
			actual[field] = r.toolRefusals
		case "taskAdmissions":
			actual[field] = len(slices.DeleteFunc(r.w.tasks.seen(), func(call string) bool { return !strings.HasPrefix(call, "begin ") }))
		case "beforeWork":
			for _, value := range expected[field].(map[string]any) {
				delete(value.(map[string]any), "sendHooks")
			}
			value := map[string]any{}
			for _, name := range names(field) {
				value[name] = r.before[name]
			}
			actual[field] = value
		default:
			r.t.Fatalf("unknown check %q", field)
		}
	}
	return actual
}

func (r *replayed) apply(step tableStep) any {
	held := r.turns[step.Turn]
	switch step.Do {
	case "start":
		return r.send(step)
	case "send":
		r.send(step)
	case "answer":
		return r.admit()
	case "holdSyncs":
		r.holding = true
	case "awaitSync":
	case "finishSync":
		r.synced = append(r.synced, step.Of)
	case "failSync":
		r.failSync = true
	case "text":
		return r.output(held, "text", "answer", step.Text)
	case "brokenText":
		r.w.service.Break(ctx, BreakCommand{held.id})
		return map[string]any{"refused": turn.StreamInvalid}
	case "item":
		return r.output(held, "item", step.Channel, step.Text)
	case "tool":
		return r.tool(held, step.Call)
	case "continue":
		return r.resume(held, step.Alter)
	case "return":
		page, known := tablePages[step.Page]
		if !known {
			r.t.Fatalf("unknown page %q", step.Page)
		}
		page.Matches, held.page = step.Text == held.text, "returned"
		// The stand-in page pressed nothing and says so under its grant.
		if page.State == turn.PageNotSubmitted {
			r.w.report(running{id: held.id, epoch: held.epoch}, held.grant, turn.SendWithheld)
		}
		result, err := r.w.service.Settle(ctx, SettleCommand{held.id, page})
		if err != nil {
			r.t.Fatal(err)
		}
		r.hear(held, result.Host, result.Code)
	case "hear":
		heard := held.heard
		if held.lost || heard == "" {
			heard = "unheard"
		}
		return map[string]any{"host": heard}
	case "hostLost":
		held.lost = true
	case "elapse":
		r.w.clock.advance(time.Duration(step.Ms) * time.Millisecond)
	case "close":
		r.w.close()
		// Closing destroys every connection, so no host hears its end.
		for _, open := range r.turns {
			open.lost = true
		}
	case "startCancel":
		r.startCancel(step.Thread, step.As)
	case "finishCancel":
		return r.finishCancel(step.As, step.Result)
	case "refuseAdmission":
		r.refusal = step.Code
	case "check":
		return r.check(step.Expect)
	default:
		r.t.Fatalf("unknown event %q", step.Do)
	}
	return nil
}

func canonical(t *testing.T, value any) any {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var decoded any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	return decoded
}

func replayEvents(t *testing.T, events []tableStep) {
	t.Helper()
	harness := newReplayed(t)
	for index, step := range events {
		actual := harness.apply(step)
		if step.Expect == nil {
			continue
		}
		// check prunes the fields it does not compare, so it runs first.
		if got, want := canonical(t, actual), canonical(t, step.Expect); !reflect.DeepEqual(got, want) {
			t.Fatalf("event %d %s %s: got %v, want %v", index, step.Do, step.Turn, got, want)
		}
		if harness.w.active() > turn.Limit {
			t.Fatal("over the limit")
		}
	}
	if faults := harness.w.tasks.faults; len(faults) != 0 {
		t.Fatal(faults)
	}
	harness.w.close()
}

func TestRouteTurnCases(t *testing.T) {
	for _, entry := range table(t).Turns {
		t.Run(entry.Name, func(t *testing.T) { replayEvents(t, entry.Events) })
	}
}

func TestSettleCells(t *testing.T) {
	settle := table(t).Settle
	covered := map[string]bool{}
	for _, row := range settle.Rows {
		stream, known := settle.Streams[row.Stream]
		if !known || len(row.Task) != len(settle.Cancels) {
			t.Fatal("row", row.Page, row.Stream)
		}
		covered[row.Page+"/"+row.Stream] = true
		for name, cancel := range settle.Cancels {
			t.Run(name+"/"+row.Page+"/"+row.Stream, func(t *testing.T) {
				start := settle.Start
				start.Tools = stream.Tools
				events := append([]tableStep{start}, stream.Events...)
				events = append(events, cancel.BeforeEnd...)
				events = append(events, tableStep{Do: "return", Turn: "a", Page: row.Page, Text: stream.FinalText})
				events = append(events, cancel.AfterEnd...)
				events = append(events, stream.BeforeHear...)
				acknowledged := []string{}
				if row.Checkpoint == "acknowledged" {
					acknowledged = []string{"a"}
				}
				events = append(events, tableStep{Do: "hear", Turn: "a", Expect: map[string]any{"host": row.Host}},
					tableStep{Do: "check", Expect: map[string]any{
						"activeTurns": 0, "held": []string{}, "task": map[string]any{"t": row.Task[name]},
						"record": map[string]any{"a": row.Record}, "acknowledged": acknowledged,
					}})
				replayEvents(t, events)
			})
		}
	}
	if len(covered) != len(tablePages)*len(settle.Streams) {
		t.Fatal("cells", len(covered))
	}
}

// Every event that can arrive while a port call is out, at every call. The
// event's answer and how the turn then ended are stated for each.

// arrive runs an event from inside a port call. It returns once the event has
// been answered or, when it cannot be until the call returns, once it waits: for
// the Stop that was already out, or in the line behind a registry call.
func (f *flow) arrive(event string) {
	before := f.w.line("t")
	done := make(chan string, 1)
	round := f.round
	state, _ := f.w.service.Inspect(ctx, InspectQuery{"t"})
	caller := &watched{Context: ctx, waiting: make(chan struct{})}
	f.w.gate.Lock()
	var joins chan struct{}
	if len(f.w.service.stops) > 0 {
		joins = caller.waiting
	}
	f.w.gate.Unlock()
	go func() { done <- f.event(caller, event, round, state.Epoch) }()
	f.w.eventually(event+" arrived", func() bool {
		select {
		case answer := <-done:
			done <- answer
			return true
		case <-joins:
			return true
		default:
			return before != nil && f.w.line("t") != before
		}
	})
	f.pending = done
}

func (f *flow) event(caller context.Context, event string, round turn.RoundID, epoch uint64) string {
	w := f.w
	switch event {
	case "cancel":
		result, err := w.service.Cancel(caller, CancelCommand{"t", epoch})
		if err != nil {
			return err.Error()
		}
		return string(result.Stop)
	case "lost":
		lost, _ := w.service.Lost(ctx, LostCommand{f.id, round})
		if !lost.Ended {
			return "nothing"
		}
		if lost.Call != "" {
			return "ended+call"
		}
		return "ended"
	case "drain":
		w.service.Drain(ctx, DrainCommand{})
		return "drained"
	case "expire":
		before := len(w.host.endings())
		w.clock.advance(turn.Lifetime)
		if len(w.host.endings()) == before {
			return "nothing"
		}
		return "ended"
	case "second":
		second, err := w.service.Receive(ctx, ReceiveCommand{requestOf("t", "b")})
		if err != nil {
			return err.Error()
		}
		if _, err := w.service.Admit(ctx, AdmitCommand{second.Turn, intent}); err != nil {
			return err.Error()
		}
		if _, err := w.service.Begin(ctx, BeginCommand{second.Turn}); err != nil {
			return err.Error()
		}
		return "begun"
	}
	f.w.t.Fatal(event)
	return ""
}

type flow struct {
	w       *world
	id      turn.ID
	round   turn.RoundID
	epoch   uint64
	steps   []string
	pending chan string
}

func (f *flow) note(step string, err error) bool {
	if err != nil {
		f.steps = append(f.steps, step+":"+err.Error())
		return false
	}
	return true
}

// admit takes the turn to a granted and reported Send.
func (f *flow) admit() bool {
	w := f.w
	received, err := w.service.Receive(ctx, ReceiveCommand{requestOf("t", "a")})
	if !f.note("receive", err) {
		return false
	}
	f.id, f.round = received.Turn, received.Round
	if _, err := w.service.Admit(ctx, AdmitCommand{f.id, intent}); !f.note("admit", err) {
		return false
	}
	if _, err := w.service.Begin(ctx, BeginCommand{f.id}); !f.note("begin", err) {
		return false
	}
	launched, err := w.service.Start(ctx, StartCommand{f.id})
	if !f.note("start", err) {
		return false
	}
	f.epoch = launched.Epoch
	return true
}

func (f *flow) send() bool {
	granted := f.w.grant(running{f.id, f.round, f.epoch})
	if granted.Permit != turn.Granted {
		word := map[turn.Permit]string{turn.DeniedDrained: "drained", turn.DeniedEnded: "ended",
			turn.DeniedCancelled: "cancelled"}[granted.Permit]
		f.steps = append(f.steps, "denied:"+word)
		f.settle(turn.PageNotSubmitted)
		return false
	}
	f.w.report(running{f.id, f.round, f.epoch}, granted.Grant, turn.SendPressed)
	return true
}

func (f *flow) settle(state turn.PageState) {
	result, err := f.w.service.Settle(ctx, SettleCommand{f.id, turn.Page{State: state, Matches: true}})
	if f.note("settle", err) {
		word := map[turn.Host]string{turn.HostNothing: "nothing", turn.HostCompleted: "completed",
			turn.HostFailed: "failed", turn.HostWaiting: "waiting"}[result.Host]
		f.steps = append(f.steps, strings.TrimSuffix(word+":"+string(result.Code), ":"))
	}
}

// The flows that together pass every port.
var flows = map[string]func(*flow){
	// A tool round and a completed answer.
	"answered": func(f *flow) {
		if !f.admit() || !f.send() {
			return
		}
		r := running{f.id, f.round, f.epoch}
		call, err := f.w.call(r, "one")
		if !f.note("call", err) {
			f.settle(turn.PageUnknown)
			return
		}
		f.w.service.Finish(ctx, FinishCommand{f.id, f.round})
		reply, err := f.w.service.Output(ctx, OutputCommand{f.id, replay("t", "a", [2]string{call.CallID, "one"})})
		if !f.note("output", err) {
			f.settle(turn.PageUnknown)
			return
		}
		f.round = reply.Round
		if _, err := f.w.service.Deliver(ctx, DeliverCommand{f.id, true}); !f.note("deliver", err) {
			f.settle(turn.PageUnknown)
			return
		}
		f.settle(turn.PageCompleted)
	},
	// A page that submitted nothing.
	"unsent": func(f *flow) {
		if f.admit() {
			f.settle(turn.PageNotSubmitted)
		}
	},
	// A Cancel of a sent turn, whose page then ends unknown.
	"cancelled": func(f *flow) {
		if !f.admit() || !f.send() {
			return
		}
		f.steps = append(f.steps, "stop:"+string(f.w.cancel("t", f.epoch)))
		f.settle(turn.PageUnknown)
	},
	// An admitted turn that nothing more happens to until it expires.
	"waiting": func(f *flow) {
		received, err := f.w.service.Receive(ctx, ReceiveCommand{requestOf("t", "a")})
		if !f.note("receive", err) {
			return
		}
		f.id, f.round = received.Turn, received.Round
		if _, err := f.w.service.Admit(ctx, AdmitCommand{f.id, intent}); !f.note("admit", err) {
			return
		}
		f.w.clock.advance(turn.Lifetime)
		f.steps = append(f.steps, "elapsed")
	},
}

func (f *flow) outcome() string {
	record := "absent"
	if f.w.records.has(keyOf("t", "a")) {
		record = "kept"
	}
	task := f.w.tasks.wrote("t")
	if task == "" {
		task = "none"
	}
	return strings.Join(f.steps, " ") + " | record " + record + " | task " + task
}

// The answers, one line a barrier: the port call and the event, then what the
// event answered, what the flow heard, the record of the turn and the task's
// writes.
const barrierAnswers = `
records.admit cancel -> page_changed | completed | record kept | task idle
records.admit lost -> ended | admit:FAROL_PROVIDER_CLOSED | record absent | task none
records.admit drain -> drained | admit:FAROL_PROVIDER_CLOSED | record absent | task none
records.admit expire -> nothing | completed | record kept | task idle
records.admit second -> begun | begin:ROUTE_B_THREAD_BUSY | record absent | task none
clock.after cancel -> page_changed | completed | record kept | task idle
clock.after lost -> ended | begin:FAROL_TURN_STATE_INVALID | record absent | task none
clock.after drain -> drained | begin:FAROL_PROVIDER_CLOSED | record absent | task none
clock.after expire -> nothing | completed | record kept | task idle
clock.after second -> begun | begin:ROUTE_B_THREAD_BUSY | record absent | task none
tasks.begin cancel -> page_changed | completed | record kept | task idle
tasks.begin lost -> ended | denied:ended nothing | record absent | task idle
tasks.begin drain -> drained | denied:drained failed:FAROL_PROVIDER_RESULT_INVALID | record absent | task idle
tasks.begin expire -> ended | denied:ended nothing | record absent | task idle
tasks.begin second -> ROUTE_B_THREAD_BUSY | completed | record kept | task idle
tasks.launch cancel -> cancelled | denied:cancelled failed:FAROL_PROVIDER_RESULT_INVALID | record absent | task cancelled
tasks.launch lost -> ended | denied:ended nothing | record absent | task idle
tasks.launch drain -> drained | denied:drained failed:FAROL_PROVIDER_RESULT_INVALID | record absent | task idle
tasks.launch expire -> ended | denied:ended nothing | record absent | task idle
tasks.launch second -> ROUTE_B_THREAD_BUSY | completed | record kept | task idle
entropy.draw cancel -> cancelled | completed | record kept | task cancelled
entropy.draw lost -> ended | call:FAROL_TOOL_CALL_STATE_INVALID nothing | record kept | task outcome_unknown
entropy.draw drain -> drained | call:FAROL_TOOL_CALL_STATE_INVALID failed:FAROL_PROVIDER_RESULT_INVALID | record kept | task outcome_unknown
entropy.draw expire -> ended | call:FAROL_TOOL_CALL_STATE_INVALID nothing | record kept | task outcome_unknown
entropy.draw second -> ROUTE_B_THREAD_BUSY | completed | record kept | task idle
host.ack cancel -> page_changed | completed | record kept | task idle
host.ack lost -> nothing | completed | record kept | task idle
host.ack drain -> drained | completed | record kept | task idle
host.ack expire -> nothing | completed | record kept | task idle
host.ack second -> begun | completed | record kept | task idle
alarm.stop cancel -> page_changed | completed | record kept | task idle
alarm.stop lost -> nothing | completed | record kept | task idle
alarm.stop drain -> drained | completed | record kept | task idle
alarm.stop expire -> nothing | completed | record kept | task idle
alarm.stop second -> begun | completed | record kept | task idle
tasks.settle cancel -> page_changed | completed | record kept | task idle
tasks.settle lost -> nothing | completed | record kept | task idle
tasks.settle drain -> drained | completed | record kept | task idle
tasks.settle expire -> nothing | completed | record kept | task idle
tasks.settle second -> begun | completed | record kept | task idle
records.release cancel -> page_changed | failed:FAROL_PROVIDER_RESULT_INVALID | record absent | task idle
records.release lost -> nothing | failed:FAROL_PROVIDER_RESULT_INVALID | record absent | task idle
records.release drain -> drained | failed:FAROL_PROVIDER_RESULT_INVALID | record absent | task idle
records.release expire -> nothing | failed:FAROL_PROVIDER_RESULT_INVALID | record absent | task idle
records.release second -> begun | failed:FAROL_PROVIDER_RESULT_INVALID | record absent | task idle
tasks.start cancel -> cancelled | stop:cancelled failed:FAROL_PROVIDER_RESULT_INVALID | record kept | task cancelled
tasks.start lost -> ended | stop:cancelled nothing | record kept | task cancelled
tasks.start drain -> drained | stop:cancelled failed:FAROL_PROVIDER_RESULT_INVALID | record kept | task cancelled
tasks.start expire -> ended | stop:cancelled nothing | record kept | task cancelled
tasks.start second -> ROUTE_B_THREAD_BUSY | stop:cancelled failed:FAROL_PROVIDER_RESULT_INVALID | record kept | task cancelled
page.stop cancel -> cancelled | stop:cancelled failed:FAROL_PROVIDER_RESULT_INVALID | record kept | task cancelled
page.stop lost -> ended | stop:cancelled nothing | record kept | task cancelled
page.stop drain -> drained | stop:cancelled failed:FAROL_PROVIDER_RESULT_INVALID | record kept | task cancelled
page.stop expire -> ended | stop:cancelled nothing | record kept | task cancelled
page.stop second -> ROUTE_B_THREAD_BUSY | stop:cancelled failed:FAROL_PROVIDER_RESULT_INVALID | record kept | task cancelled
tasks.finish cancel -> not_running | stop:cancelled failed:FAROL_PROVIDER_RESULT_INVALID | record kept | task cancelled
tasks.finish lost -> ended | stop:cancelled nothing | record kept | task cancelled
tasks.finish drain -> drained | stop:cancelled failed:FAROL_PROVIDER_RESULT_INVALID | record kept | task cancelled
tasks.finish expire -> ended | stop:cancelled nothing | record kept | task cancelled
tasks.finish second -> ROUTE_B_THREAD_BUSY | stop:cancelled failed:FAROL_PROVIDER_RESULT_INVALID | record kept | task cancelled
host.ended cancel -> page_changed | elapsed | record absent | task none
host.ended lost -> nothing | elapsed | record absent | task none
host.ended drain -> drained | elapsed | record absent | task none
host.ended expire -> nothing | elapsed | record absent | task none
host.ended second -> begun | elapsed | record absent | task none
`

func TestEveryEventAtEveryPortCall(t *testing.T) {
	points := []struct{ flow, port string }{
		{"answered", "records.admit"}, {"answered", "clock.after"}, {"answered", "tasks.begin"},
		{"answered", "tasks.launch"}, {"answered", "entropy.draw"}, {"answered", "host.ack"},
		{"answered", "alarm.stop"}, {"answered", "tasks.settle"}, {"unsent", "records.release"},
		{"cancelled", "tasks.start"}, {"cancelled", "page.stop"}, {"cancelled", "tasks.finish"},
		{"waiting", "host.ended"},
	}
	var report []string
	for _, point := range points {
		for _, event := range []string{"cancel", "lost", "drain", "expire", "second"} {
			name := point.port + " " + event
			w := newWorld(t)
			w.strict = false
			f := &flow{w: w}
			arrived := false
			w.at[point.port] = func() {
				arrived = true
				f.arrive(event)
			}
			flows[point.flow](f)
			if !arrived {
				t.Fatal(name, "never arrived", f.outcome())
			}
			answer := got(t, f.pending)
			report = append(report, fmt.Sprintf("%s -> %s | %s", name, answer, f.outcome()))
			if len(w.tasks.faults) != 0 {
				t.Error(name, w.tasks.faults)
			}
			w.close()
			if w.clock.armed() != 0 || w.service.running != 0 || len(w.service.stops) != 0 {
				t.Error(name, "left", w.clock.armed(), w.service.running)
			}
		}
	}
	want := strings.Split(strings.Trim(barrierAnswers, "\n"), "\n")
	if len(want) != len(report) {
		t.Fatal("barriers", len(report), "answers", len(want))
	}
	for i, line := range report {
		if line != want[i] {
			t.Errorf("got  %s\nwant %s", line, want[i])
		}
	}
}

// Ten requests at once give eight turns, and the refused ones leave nothing.
func TestTenRequestsAtOnceGiveEight(t *testing.T) {
	for range 50 {
		w := newWorld(t)
		w.strict = false
		start := make(chan struct{})
		answers := make(chan error, 10)
		for n := range 10 {
			go func() {
				<-start
				got, err := w.service.Receive(ctx, ReceiveCommand{requestOf(fmt.Sprint("t", n), "a")})
				if err == nil {
					_, err = w.service.Admit(ctx, AdmitCommand{got.Turn, intent})
				}
				answers <- err
			}()
		}
		close(start)
		admitted, busy := 0, 0
		for range 10 {
			switch err := <-answers; {
			case err == nil:
				admitted++
			case errors.Is(err, turn.ProviderBusy):
				busy++
			default:
				t.Fatal(err)
			}
		}
		if admitted != 8 || busy != 2 || w.active() != 8 || len(w.records.kept) != 8 || w.clock.armed() != 8 {
			t.Fatal(admitted, busy, w.active(), len(w.records.kept))
		}
		w.close()
		if w.clock.armed() != 0 || len(w.records.kept) != 0 {
			t.Fatal("kept", w.clock.armed(), len(w.records.kept))
		}
	}
}

// swarm drives many turns at once. Each worker answers every receipt as an
// adapter must, while Cancels, losses, expiries and a drain arrive at random.
type swarm struct {
	w *world

	mu sync.Mutex
	// possible counts, per turn key, the Sends that may have left.
	possible map[string]int
	stops    int
	reached  map[string]int
}

func (s *swarm) count(event string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reached[event]++
}

func (s *swarm) turn(random *rand.Rand, thread, name string) {
	w, service := s.w, s.w.service
	received, err := service.Receive(ctx, ReceiveCommand{requestOf(thread, name)})
	if err != nil {
		s.count("receive:" + err.Error())
		return
	}
	id, round := received.Turn, received.Round
	lose := func() {
		if random.IntN(10) == 0 {
			if lost, _ := service.Lost(ctx, LostCommand{id, round}); lost.Ended {
				s.count("lost")
			}
		}
	}
	if random.IntN(12) == 0 {
		if _, err := service.Abandon(ctx, AbandonCommand{id}); err != nil {
			s.w.t.Error("abandon", err)
		}
		return
	}
	if _, err := service.Admit(ctx, AdmitCommand{id, intent}); err != nil {
		return
	}
	lose()
	if _, err := service.Begin(ctx, BeginCommand{id}); err != nil {
		s.count("begin:" + err.Error())
		return
	}
	if random.IntN(10) == 0 {
		if _, err := service.Refuse(ctx, RefuseCommand{id, "TASK_ROUTE_BUSY"}); err != nil {
			s.w.t.Error("refuse", err)
		}
		return
	}
	launched, err := service.Start(ctx, StartCommand{id})
	if err != nil {
		s.w.t.Error("start", err)
		return
	}
	epoch := launched.Epoch
	lose()
	// Two askers of one page: only one of them may be granted at a time.
	var asking sync.WaitGroup
	for range 2 {
		asking.Add(1)
		outcome := []turn.Activation{turn.SendPressed, turn.SendLost, turn.SendNothing, turn.SendDeclined}[random.IntN(4)]
		silent := random.IntN(6) == 0
		go func() {
			defer asking.Done()
			for range 3 {
				granted, _ := service.Grant(ctx, GrantCommand{id, epoch})
				if granted.Permit != turn.Granted {
					continue
				}
				s.count("granted")
				left := silent || outcome == turn.SendPressed || outcome == turn.SendLost
				if left {
					s.mu.Lock()
					s.possible[requestOf(thread, name).Key]++
					s.mu.Unlock()
				}
				if !silent {
					service.Report(ctx, ReportCommand{id, epoch, granted.Grant, outcome})
				}
			}
		}()
	}
	// Every draw of this worker's random source is made on this goroutine.
	// Half the Cancels come between the Send and the settlement, so that the
	// page is asked whatever the scheduler does.
	cancelling, late := random.IntN(3) == 0, random.IntN(2) == 0
	asked, cancels := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(cancels)
		if late {
			<-asked
		}
		if cancelling {
			state, _ := service.Inspect(ctx, InspectQuery{thread})
			var both sync.WaitGroup
			for range 3 {
				both.Add(1)
				go func() {
					defer both.Done()
					result, err := service.Cancel(ctx, CancelCommand{thread, state.Epoch})
					if err != nil || result.Stop == "" {
						s.w.t.Error("an unanswered Cancel", err)
						return
					}
					s.count("stop:" + string(result.Stop))
				}()
			}
			both.Wait()
		}
	}()
	asking.Wait()
	close(asked)
	if late {
		<-cancels
	}
	if random.IntN(2) == 0 {
		if issued, err := w.call(running{id: id}, "one"); err == nil {
			service.Finish(ctx, FinishCommand{id, round})
			if reply, err := service.Output(ctx, OutputCommand{id, replay(thread, name, [2]string{issued.CallID, "one"})}); err == nil {
				round = reply.Round
				s.count("answered")
			}
		}
	}
	service.Deliver(ctx, DeliverCommand{id, true})
	lose()
	s.mu.Lock()
	sent := s.possible[requestOf(thread, name).Key] > 0
	s.mu.Unlock()
	state := turn.PageNotSubmitted
	if sent {
		state = []turn.PageState{turn.PageCompleted, turn.PageUnknown}[random.IntN(2)]
	}
	settled, err := service.Settle(ctx, SettleCommand{id, turn.Page{State: state, Matches: true}})
	if err != nil {
		s.w.t.Error("settle", err)
		return
	}
	s.count(fmt.Sprint("host:", settled.Host))
	// A call left pending is answered by nobody now; the host is lost.
	if settled.Host == turn.HostWaiting {
		service.Lost(ctx, LostCommand{id, round})
	}
	<-cancels
}

func TestConcurrentTurnsKeepTheRules(t *testing.T) {
	before := runtime.NumGoroutine()
	reached := map[string]int{}
	for seed := range uint64(30) {
		w := newWorld(t)
		w.strict = false
		evidence := []turn.Stop{turn.StopCancelled, turn.StopUnknown, turn.StopChanged, turn.StopIdle}
		var page sync.Mutex
		answers := rand.New(rand.NewPCG(7, seed))
		w.page.stop = func(context.Context, string, uint64) turn.Stop {
			page.Lock()
			defer page.Unlock()
			return evidence[answers.IntN(len(evidence))]
		}
		s := &swarm{w: w, possible: map[string]int{}, reached: reached}
		var workers sync.WaitGroup
		for n := range 10 {
			workers.Add(1)
			go func() {
				defer workers.Done()
				random := rand.New(rand.NewPCG(seed, uint64(n)))
				for m := range 6 {
					s.turn(random, fmt.Sprint("t", random.IntN(6)), fmt.Sprint(n, "-", m))
				}
			}()
		}
		stopped := make(chan struct{})
		go func() {
			defer close(stopped)
			random := rand.New(rand.NewPCG(11, seed))
			for n := range 40 {
				w.clock.advance(time.Duration(random.IntN(90)) * time.Second)
				if n == 35 && seed%5 == 0 {
					w.service.Drain(ctx, DrainCommand{})
				}
				time.Sleep(20 * time.Microsecond)
			}
		}()
		done := make(chan struct{})
		go func() {
			defer close(done)
			workers.Wait()
			<-stopped
		}()
		got(t, done)
		w.close()

		for key, n := range s.possible {
			if n != 1 {
				t.Fatal("seed", seed, "possible Sends of one turn", n)
			}
			if !w.records.has(key) {
				t.Fatal("seed", seed, "released a turn that may have sent")
			}
		}
		if w.active() != 0 || len(w.service.turns) != 0 || len(w.service.stops) != 0 || w.clock.armed() != 0 ||
			w.service.running != 0 || len(w.service.writes) != 0 {
			t.Fatal("seed", seed, "unfinished", w.active(), len(w.service.turns), len(w.service.stops), w.clock.armed())
		}
		for thread := range w.tasks.tasks {
			if state, _ := w.service.Inspect(ctx, InspectQuery{thread}); state.Held {
				t.Fatal("seed", seed, "held", thread)
			}
		}
		if len(w.tasks.faults) != 0 {
			t.Fatal("seed", seed, w.tasks.faults)
		}
	}
	for _, event := range []string{"granted", "answered", "lost", "begin:" + string(turn.ThreadBusy),
		"stop:cancelled", "stop:outcome_unknown",
		fmt.Sprint("host:", turn.HostCompleted), fmt.Sprint("host:", turn.HostFailed)} {
		if reached[event] == 0 {
			t.Error("never reached", event)
		}
	}
	t.Log(reached)
	deadline := time.Now().Add(20 * time.Second)
	for runtime.NumGoroutine() > before {
		if time.Now().After(deadline) {
			t.Fatal("goroutines left", runtime.NumGoroutine(), before)
		}
		time.Sleep(time.Millisecond)
	}
}

// A process that dies after any step leaves the record store to decide what a
// repeat of the request hears in the next one.
func TestRestartAfterEachStep(t *testing.T) {
	ready := func(w *world) running { return w.started("t", "a") }
	for name, test := range map[string]struct {
		run    func(w *world)
		repeat turn.Code
	}{
		"received":  {func(w *world) { w.receive("t", "a") }, ""},
		"abandoned": {func(w *world) { w.service.Abandon(ctx, AbandonCommand{w.receive("t", "a").Turn}) }, ""},
		"admitted":  {func(w *world) { w.admitted("t", "a") }, turn.AlreadySubmitted},
		"begun":     {func(w *world) { w.begun("t", "a") }, turn.AlreadySubmitted},
		"started":   {func(w *world) { ready(w) }, turn.AlreadySubmitted},
		"granted":   {func(w *world) { w.grant(ready(w)) }, turn.AlreadySubmitted},
		"unreported grant, not submitted": {func(w *world) {
			r := ready(w)
			w.grant(r)
			w.settle(r, turn.PageNotSubmitted)
		}, turn.AlreadySubmitted},
		"withheld grant, not submitted": {func(w *world) {
			r := ready(w)
			w.report(r, w.grant(r).Grant, turn.SendWithheld)
			w.settle(r, turn.PageNotSubmitted)
		}, ""},
		"sent":      {func(w *world) { w.sent("t", "a") }, turn.AlreadySubmitted},
		"completed": {func(w *world) { w.answer(w.sent("t", "a")) }, turn.AlreadySubmitted},
		"unknown":   {func(w *world) { w.settle(ready(w), turn.PageUnknown) }, turn.AlreadySubmitted},
		"unsent":    {func(w *world) { w.settle(ready(w), turn.PageNotSubmitted) }, ""},
		"refused": {func(w *world) {
			w.service.Refuse(ctx, RefuseCommand{w.begun("t", "a").Turn, "TASK_ROUTE_BUSY"})
		}, ""},
		"begin refused": {func(w *world) {
			w.tasks.answers["begin"] = peer.TaskAnswer{Outcome: peer.TaskUnreadable}
			w.service.Begin(ctx, BeginCommand{w.admitted("t", "a").Turn})
		}, ""},
		"launch unproven": {func(w *world) {
			w.tasks.answers["launch"] = peer.TaskAnswer{Outcome: peer.TaskUnreadable}
			w.service.Start(ctx, StartCommand{w.begun("t", "a").Turn})
		}, ""},
		"lost before begin": {func(w *world) {
			got := w.admitted("t", "a")
			w.service.Lost(ctx, LostCommand{got.Turn, got.Round})
		}, ""},
		"expired before begin": {func(w *world) {
			w.admitted("t", "a")
			w.clock.advance(turn.Lifetime)
		}, ""},
		"closed before begin": {func(w *world) {
			w.admitted("t", "a")
			w.close()
		}, ""},
		"closed while running": {func(w *world) {
			ready(w)
			w.close()
		}, turn.AlreadySubmitted},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			root := filepath.Join(t.TempDir(), "provider-turns")
			store := func() repo.TurnAdmissionStore {
				records, err := admission.New(root, w.clock)
				if err != nil {
					t.Fatal(err)
				}
				return records
			}
			w.service = w.open(store())
			test.run(w)
			// The next process has nothing of this one but the directory.
			w.tasks.tasks = map[string]*task{}
			w.service = w.open(store())
			again := w.receive("t", "a")
			_, err := w.service.Admit(ctx, AdmitCommand{again.Turn, intent})
			if test.repeat == "" && err != nil || test.repeat != "" && !errors.Is(err, test.repeat) {
				t.Fatal(err, "want", test.repeat)
			}
		})
	}
}

// The other answers of the real store: another intent, and a record that cannot
// be read back, which is never granted.
func TestRestartWithAnotherIntentOrAnUnreadableRecord(t *testing.T) {
	w := newWorld(t)
	root := filepath.Join(t.TempDir(), "provider-turns")
	records, err := admission.New(root, w.clock)
	if err != nil {
		t.Fatal(err)
	}
	w.service = w.open(records)
	w.admitted("t", "a")
	w.service = w.open(records)
	again := w.receive("t", "a")
	if _, err := w.service.Admit(ctx, AdmitCommand{again.Turn, sum("another")}); !errors.Is(err, turn.IntentConflict) {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 1 {
		t.Fatal(entries, err)
	}
	if err := os.WriteFile(filepath.Join(root, entries[0].Name()), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	again = w.receive("t", "a")
	if _, err := w.service.Admit(ctx, AdmitCommand{again.Turn, intent}); !errors.Is(err, turn.StateUnknown) {
		t.Fatal(err)
	}
	if permit := w.grant(running{id: again.Turn, epoch: 1}).Permit; permit != turn.DeniedEnded {
		t.Fatal(permit)
	}
}
