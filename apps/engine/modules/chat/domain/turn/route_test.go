package turn

// Replays tests/fixtures/route-turn-cases.json, the table the TypeScript Route B
// composition is held to. The harness stands in for the adapter and the service:
// HTTP statuses, stream numbering and text comparison, the record store and its
// syncs, the host's connection and the page are its own, and it tells the Route
// only the facts. It grants the Send when a page starts, because today's Route B
// page sends without asking. No case is left out; a word, check or field the
// harness does not know fails the case. The sync words only delay the record
// answer: the syncs that beforeWork lists are the harness's own account, so the
// durable order of the record store is not proven here.
//
// Two differences from the replay in TypeScript are intended or unavoidable:
//   - beforeWork.sendHooks is not compared: today the page run gets no hooks,
//     and here every Send takes a grant (see grant_test.go);
//   - the limit is checked and the slot taken in one step, which no case of the
//     table can show (see TestRequestsAtOnceCannotPassTheLimit).

import (
	"bytes"
	hashes "crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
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
	Code    Code           `json:"code"`
	As      string         `json:"as"`
	Of      string         `json:"of"`
	Result  Stop           `json:"result"`
	Expect  map[string]any `json:"expect"`
}

type tableRow struct {
	Page       string              `json:"page"`
	Stream     string              `json:"stream"`
	Host       string              `json:"host"`
	Record     string              `json:"record"`
	Checkpoint string              `json:"checkpoint"`
	Task       map[string][]string `json:"task"`
	Known      string              `json:"known"`
}

type tableFile struct {
	Turns []struct {
		Name   string      `json:"name"`
		Events []tableStep `json:"events"`
	} `json:"turns"`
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
		Rows []tableRow `json:"rows"`
	} `json:"settle"`
	Grant struct {
		Note    string            `json:"note"`
		Answers map[string]string `json:"answers"`
		Rows    []grantRow        `json:"rows"`
	} `json:"grant"`
}

// strict refuses a field the harness would otherwise drop without a word.
func strict(t *testing.T, raw []byte, into any) {
	t.Helper()
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(into); err != nil {
		t.Fatal(err)
	}
}

func routeTable(t *testing.T) tableFile {
	t.Helper()
	raw, err := os.ReadFile("../../../../../../tests/fixtures/route-turn-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var sections map[string]json.RawMessage
	strict(t, raw, &sections)
	var table tableFile
	strict(t, sections["turns"], &table.Turns)
	strict(t, sections["settle"], &table.Settle)
	strict(t, sections["grant"], &table.Grant)
	if len(table.Turns) == 0 || len(table.Settle.Rows) == 0 || len(table.Grant.Rows) == 0 {
		t.Fatal("the table is empty")
	}
	stricter(t, &table)
	return table
}

// stricterFile is tests/fixtures/route-turn-stricter.json: where this owner
// differs from the shared table on purpose.
type stricterFile struct {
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
	// Turns replaces the expectation of one event of a named case.
	Turns []struct {
		Name   string         `json:"name"`
		Event  int            `json:"event"`
		Reason string         `json:"reason"`
		Was    map[string]any `json:"was"`
		Now    map[string]any `json:"now"`
	} `json:"turns"`
}

// stricter puts the deliberate answers over the table. Every entry must still
// name what the table says and must change it.
func stricter(t *testing.T, table *tableFile) {
	t.Helper()
	raw, err := os.ReadFile("../../../../../../tests/fixtures/route-turn-stricter.json")
	if err != nil {
		t.Fatal(err)
	}
	var list stricterFile
	strict(t, raw, &list)
	for _, entry := range list.Settle.Rows {
		n := slices.IndexFunc(table.Settle.Rows, func(row tableRow) bool { return row.Page == entry.Page && row.Stream == entry.Stream })
		if n < 0 || len(entry.Was) == 0 || len(entry.Was) != len(entry.Now) {
			t.Fatal("no such row", entry.Page, entry.Stream)
		}
		for cancel, was := range entry.Was {
			now := entry.Now[cancel]
			if !slices.Equal(table.Settle.Rows[n].Task[cancel], was) || len(now) == 0 || slices.Equal(was, now) {
				t.Fatal("stale difference", entry.Page, entry.Stream, cancel)
			}
			table.Settle.Rows[n].Task[cancel] = now
		}
	}
	for _, entry := range list.Turns {
		found := false
		for _, turns := range table.Turns {
			if turns.Name != entry.Name || entry.Event < 0 || entry.Event >= len(turns.Events) {
				continue
			}
			step := &turns.Events[entry.Event]
			if entry.Reason == "" || !reflect.DeepEqual(step.Expect, entry.Was) || reflect.DeepEqual(entry.Was, entry.Now) {
				t.Fatal("stale difference", entry.Name, entry.Event)
			}
			step.Expect, found = entry.Now, true
		}
		if !found {
			t.Fatal("no such event", entry.Name, entry.Event)
		}
	}
}

func sum(value string) string {
	digest := hashes.Sum256([]byte(value))
	return hex.EncodeToString(digest[:])
}

type issuedCall struct{ name, id, digest string }

// ticket is one Cancel: the thread and the Stop the page was asked for.
type ticket struct {
	thread  string
	request StopID
}

type hostTurn struct {
	name, thread, key string
	id                ID
	round             RoundID
	page, text, mode  string
	tools, lost       bool
	heard             string
	calls             []issuedCall
	answered          int
	epoch             uint64
	grant             GrantID
}

type replay struct {
	t            *testing.T
	route        Route
	now          time.Time
	turns        map[string]*hostTurn
	threads      []string
	records      map[string]bool
	writes       map[string][]string
	tickets      map[string]ticket
	acknowledged []string
	toolRefusals map[string]string
	before       map[string]any
	admissions   int
	refusal      Code
	holding      bool
	failSync     bool
	synced       []string
	parked       *hostTurn
}

func newReplay(t *testing.T) *replay {
	return &replay{t: t, now: time.Unix(1_700_000_000, 0), turns: map[string]*hostTurn{},
		records: map[string]bool{}, writes: map[string][]string{}, acknowledged: []string{},
		toolRefusals: map[string]string{}, before: map[string]any{}, tickets: map[string]ticket{}}
}

func key(thread, turn string) string { return sum("identity|" + thread + "|" + turn) }

func refused(code Code) map[string]any {
	http := 409
	if code == ProviderBusy || code == JournalUnavailable {
		http = 503
	}
	return map[string]any{"http": http, "code": code}
}

func (r *replay) byID(id ID) *hostTurn {
	for _, turn := range r.turns {
		if turn.id == id {
			return turn
		}
	}
	r.t.Fatalf("no turn %d", id)
	return nil
}

func (r *replay) send(step tableStep) any {
	turn := &hostTurn{name: step.Turn, thread: step.Thread, key: key(step.Thread, step.Turn), page: "not started", tools: step.Tools}
	route, receipt := r.route.Receive(Request{Thread: turn.thread, Key: turn.key, Binding: sum("binding|" + turn.key)})
	r.route = route
	if !slices.Contains(r.threads, turn.thread) {
		r.threads = append(r.threads, turn.thread)
	}
	// A repeat of a turn that reached its page keeps that turn.
	if known := r.turns[turn.name]; known == nil || known.page == "not started" {
		r.turns[turn.name] = turn
	}
	r.synced = []string{}
	if receipt.Code != "" {
		return refused(receipt.Code)
	}
	turn.id, turn.round, r.parked = receipt.Turn, receipt.Round, turn
	if r.holding {
		return nil
	}
	return r.admit()
}

// admit runs the steps the service takes between the record and the page.
func (r *replay) admit() any {
	turn := r.parked
	r.parked = nil
	answer := RecordAdmitted
	switch {
	case r.records[turn.key]:
		answer = RecordReplayed
	case r.failSync:
		// What was written stays.
		r.records[turn.key], r.failSync, answer = true, false, RecordUnknown
	default:
		r.records[turn.key] = true
		if len(r.synced) == 0 {
			r.synced = []string{"file", "directory"}
		}
	}
	route, step := r.route.Admit(turn.id, answer, r.now)
	r.route = route
	r.release(turn, step.Release)
	if step.Code != "" {
		return refused(step.Code)
	}
	route, step = r.route.Claim(turn.id)
	r.route = route
	r.release(turn, step.Release)
	if step.Code != "" {
		return map[string]any{"failed": step.Code}
	}
	r.admissions++
	atAdmission := slices.Clone(r.synced)
	if r.refusal != "" {
		route, settlement := r.route.Refuse(turn.id, r.refusal)
		r.route, r.refusal = route, ""
		r.settled(turn, settlement)
		return map[string]any{"failed": settlement.Code}
	}
	route, step = r.route.Advance(turn.id)
	r.route = route
	epoch := step.Epoch
	route, step = r.route.Start(turn.id)
	r.route = route
	if step.Code != "" {
		r.t.Fatalf("start: %s", step.Code)
	}
	route, permit, grant := r.route.Grant(turn.id, epoch)
	r.route, turn.epoch, turn.grant = route, epoch, grant
	if permit != Granted {
		r.t.Fatalf("grant: %d", permit)
	}
	turn.page = "running"
	r.before[turn.name] = map[string]any{"syncedAtAdmission": atAdmission, "syncedAtPage": slices.Clone(r.synced)}
	return map[string]any{"page": "started"}
}

func (r *replay) release(turn *hostTurn, release bool) {
	if release {
		delete(r.records, turn.key)
	}
}

func (r *replay) settled(turn *hostTurn, settlement Settlement) {
	r.release(turn, settlement.Release)
	if settlement.Acknowledge {
		r.acknowledged = append(r.acknowledged, turn.name)
	}
	r.write(turn.thread, settlement.Task)
	r.hear(turn, settlement)
}

func (r *replay) hear(turn *hostTurn, settlement Settlement) {
	switch settlement.Host {
	case HostCompleted:
		turn.heard = "completed"
	case HostFailed:
		turn.heard = "failed:" + string(settlement.Code)
	}
}

func (r *replay) write(thread string, write Write) bool {
	value, ok := map[Write]string{TaskIdle: "idle", TaskUnknown: "outcome_unknown", TaskCancelled: "cancelled"}[write]
	if ok {
		r.writes[thread] = append(r.writes[thread], value)
	}
	return ok
}

func (r *replay) end(ending Ending) {
	turn := r.byID(ending.Turn)
	r.release(turn, ending.Release)
	for _, call := range turn.calls {
		if call.id == ending.Call {
			r.toolRefusals[call.name] = string(ending.Code)
		}
	}
	turn.heard = "failed:" + string(ending.Code)
}

func (r *replay) lose(turn *hostTurn) {
	route, ending := r.route.Lost(turn.id, turn.round)
	r.route = route
	r.end(ending)
}

// output is the adapter's part of a text delta or a visible item: the mode and
// the numbering are its own, the state of the turn is the Route's.
func (r *replay) output(turn *hostTurn, mode, channel, text string) any {
	if turn.mode != "" && turn.mode != mode {
		route, code := r.route.Break(turn.id)
		r.route = route
		return map[string]any{"refused": code}
	}
	turn.mode = mode
	route, code := r.route.Deliver(turn.id, channel == "answer")
	r.route = route
	if code != "" {
		return map[string]any{"refused": code}
	}
	if mode == "item" && channel == "answer" && turn.text != "" {
		turn.text += "\n\n"
	}
	if channel == "answer" {
		turn.text += text
	}
	if turn.lost {
		if mode == "item" {
			r.lose(turn)
		}
		return map[string]any{"refused": HostLost}
	}
	return map[string]any{"accepted": true}
}

func (r *replay) tool(turn *hostTurn, name string) any {
	if !turn.tools {
		r.t.Fatal("a tool on a turn that offers none")
	}
	entropy := fmt.Sprintf("%016x", len(turn.calls)+1)
	digest := sum("call|" + name)
	route, issue := r.route.Call(turn.id, entropy, digest)
	r.route = route
	if issue.Code != "" {
		r.toolRefusals[name] = string(issue.Code)
		return map[string]any{"refused": issue.Code}
	}
	turn.calls = append(turn.calls, issuedCall{name, issue.CallID, digest})
	if turn.lost {
		r.lose(turn)
		return map[string]any{"refused": HostLost}
	}
	turn.heard = "tool"
	return map[string]any{"issued": true}
}

func (r *replay) resume(turn *hostTurn, alter string) any {
	var calls, outputs []Echo
	for _, call := range turn.calls {
		calls = append(calls, Echo{ID: call.id, Digest: call.digest})
		outputs = append(outputs, Echo{ID: call.id, Digest: sum("out-" + call.name)})
	}
	other := func(id string) string {
		last := "0"
		if strings.HasSuffix(id, "0") {
			last = "1"
		}
		return id[:len(id)-1] + last
	}
	identity := turn.key
	switch alter {
	case "":
	case "earlierRound":
		calls, outputs = calls[:1], outputs[:1]
	case "callId":
		calls[0].ID, outputs[0].ID = other(calls[0].ID), other(outputs[0].ID)
	case "outputCallId":
		outputs[0].ID = other(outputs[0].ID)
	case "identity":
		identity = key(turn.thread, turn.name+"-other")
	default:
		r.t.Fatalf("unknown alter %q", alter)
	}
	binding := sum("binding|" + identity)
	var mentions []Mention
	for _, echo := range append(slices.Clone(calls), outputs...) {
		mentions = append(mentions, Mention{ID: echo.ID, Call: true})
	}
	route, receipt := r.route.Receive(Request{Thread: turn.thread, Key: identity, Binding: binding, Mentions: mentions})
	r.route = route
	if receipt.Code != "" {
		return refused(receipt.Code)
	}
	if !receipt.Continuation {
		r.t.Fatal("a continuation was taken for a new turn")
	}
	route, reply := r.route.Output(receipt.Turn, Replay{Key: identity, Binding: binding, Calls: calls, Outputs: outputs})
	r.route = route
	if reply.Code != "" {
		answer := refused(reply.Code)
		answer["why"] = reply.Reason
		return answer
	}
	turn.round, turn.lost, turn.heard = reply.Round, false, ""
	r.hear(turn, reply.Settlement)
	name := turn.calls[turn.answered].name
	if turn.calls[turn.answered].id != reply.CallID {
		r.t.Fatalf("the output went to %s", reply.CallID)
	}
	turn.answered++
	return map[string]any{"round": "open", "toolOutput": "out-" + name}
}

var tablePages = map[string]Page{
	"completed":            {State: PageCompleted},
	"outcome_unknown":      {State: PageUnknown, Code: "CHATGPT_TASK_TIMEOUT"},
	"failed_before_submit": {State: PageNotSubmitted, Code: "CHATGPT_SUBMIT_UNAVAILABLE"},
	"not_authenticated":    {State: PageNotSubmitted, Code: "CHATGPT_SIGN_IN_REQUIRED"},
	"fails":                {State: PageUnknown, Code: "CHATGPT_TASK_ERROR"},
}

func (r *replay) check(expected map[string]any) map[string]any {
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
			actual[field] = r.route.Active()
		case "held":
			held := []string{}
			for _, thread := range r.threads {
				if r.route.Held(thread) {
					held = append(held, thread)
				}
			}
			actual[field] = held
		case "task":
			value := map[string]any{}
			for _, thread := range names(field) {
				value[thread] = append([]string{}, r.writes[thread]...)
			}
			actual[field] = value
		case "record", "pages":
			value := map[string]any{}
			for _, name := range names(field) {
				turn := r.turns[name]
				switch {
				case field == "pages":
					value[name] = turn.page
				case r.records[turn.key]:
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
			actual[field] = r.admissions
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

func (r *replay) apply(step tableStep) any {
	turn := r.turns[step.Turn]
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
		return r.output(turn, "text", "answer", step.Text)
	case "brokenText":
		route, code := r.route.Break(turn.id)
		r.route = route
		return map[string]any{"refused": code}
	case "item":
		return r.output(turn, "item", step.Channel, step.Text)
	case "tool":
		return r.tool(turn, step.Call)
	case "continue":
		return r.resume(turn, step.Alter)
	case "return":
		page, known := tablePages[step.Page]
		if !known {
			r.t.Fatalf("unknown page %q", step.Page)
		}
		page.Matches, turn.page = step.Text == turn.text, "returned"
		// The stand-in page pressed nothing and says so under its grant: a
		// page that did not could not prove a non-submission.
		if page.State == PageNotSubmitted {
			r.route, _ = r.route.Report(turn.id, turn.epoch, turn.grant, SendWithheld)
		}
		route, settlement := r.route.Settle(turn.id, page)
		r.route = route
		r.settled(turn, settlement)
	case "hear":
		heard := turn.heard
		if turn.lost || heard == "" {
			heard = "unheard"
		}
		return map[string]any{"host": heard}
	case "hostLost":
		turn.lost = true
	case "elapse":
		route, endings := r.route.Expire(r.now.Add(time.Duration(step.Ms) * time.Millisecond))
		r.route, r.now = route, r.now.Add(time.Duration(step.Ms)*time.Millisecond)
		for _, ending := range endings {
			r.end(ending)
		}
	case "close":
		route, endings := r.route.Close()
		r.route = route
		for _, ending := range endings {
			r.end(ending)
		}
		// Closing destroys every connection, so no host hears its end.
		for _, open := range r.turns {
			open.lost = true
		}
	case "startCancel":
		route, answer := r.route.Cancel(step.Thread, r.route.Epoch(step.Thread))
		r.route = route
		r.write(step.Thread, answer.Task)
		r.tickets[step.As] = ticket{step.Thread, answer.Request}
	case "finishCancel":
		asked := r.tickets[step.As]
		route, _, write := r.route.Stopped(asked.thread, asked.request, step.Result)
		r.route = route
		return map[string]any{"written": r.write(asked.thread, write)}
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
	harness := newReplay(t)
	for index, step := range events {
		actual := harness.apply(step)
		if step.Expect == nil {
			continue
		}
		// check prunes the fields it does not compare, so it runs first.
		if got, want := canonical(t, actual), canonical(t, step.Expect); !reflect.DeepEqual(got, want) {
			t.Fatalf("event %d %s %s: got %v, want %v", index, step.Do, step.Turn, got, want)
		}
		if harness.route.Active() > Limit {
			t.Fatal("over the limit")
		}
	}
}

func TestRouteTurnCases(t *testing.T) {
	for _, entry := range routeTable(t).Turns {
		t.Run(entry.Name, func(t *testing.T) { replayEvents(t, entry.Events) })
	}
}
