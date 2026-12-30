package codex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	task "github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// newLookupFixture is a client qualified to look for a lost turn, after a known
// one or in a thread that had none.
func newLookupFixture(t *testing.T) (*Client, *pipeFixture) {
	t.Helper()
	c, f := newFollowupFixture(t)
	c.message = messageQualification(c.selection)
	return c, f
}

func TestSourceOnlyNewTurnNamesExactlyOneOrCannotTell(t *testing.T) {
	row := func(id, status string) any { return map[string]any{"id": id, "status": status} }
	parent, added := row("turn-exact", "completed"), row("turn-lost", "inProgress")
	cases := map[string]struct {
		known, more bool
		rows        []any
		want        string
		unread      bool
	}{
		"one after the known turn":        {known: true, rows: []any{added, parent}, want: "turn-lost"},
		"older history past the known":    {known: true, more: true, rows: []any{added, parent}, want: "turn-lost"},
		"only turn of an empty thread":    {rows: []any{added}, want: "turn-lost"},
		"nothing after the known turn":    {known: true, rows: []any{parent}},
		"known turn not reached":          {known: true, more: true, rows: []any{added, row("turn-other", "completed")}},
		"short page before the known":     {known: true, more: true, rows: []any{added}, unread: true},
		"page without a turn":             {known: true, more: true, rows: []any{}, unread: true},
		"page without a turn, no known":   {more: true, rows: []any{}, unread: true},
		"known turn still running":        {known: true, rows: []any{added, row("turn-exact", "inProgress")}, unread: true},
		"known turn gone":                 {known: true, rows: []any{added}, unread: true},
		"known turn listed twice":         {known: true, rows: []any{parent, parent}, unread: true},
		"unrecognized status":             {known: true, rows: []any{row("turn-lost", "queued"), parent}, unread: true},
		"malformed row":                   {known: true, rows: []any{"turn-lost", parent}, unread: true},
		"empty thread":                    {rows: []any{}},
		"two turns of an empty thread":    {rows: []any{added, parent}},
		"more turns than the empty reach": {more: true, rows: []any{added}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			c, f := newLookupFixture(t)
			f.handle = func(q fixtureRequest) (any, bool) {
				if q.method == "thread/items/list" {
					return openedWith(q, userMessage("op-lost", "lost message")), false
				}
				if q.method != "thread/turns/list" {
					return f.response(q)
				}
				var next any
				if tc.more {
					next = "older"
				}
				return map[string]any{"data": tc.rows, "nextCursor": next}, false
			}
			known := task.Reference{ThreadID: "thread-exact"}
			if tc.known {
				known = completeRef()
			}
			id, found, err := c.NewTurn(context.Background(), c.selection.Binding, known, "op-lost")
			if id != tc.want || found != (tc.want != "") || errors.Is(err, task.ErrUnknown) != tc.unread || (err != nil) != tc.unread {
				t.Fatal(id, found, err)
			}
			if len(f.seen("thread/start"))+len(f.seen("turn/start"))+len(f.seen("turn/steer"))+len(f.seen("turn/interrupt")) != 0 {
				t.Fatal("a read sent an effect")
			}
		})
	}
}

// Without the follow-up witness the order of the history is not qualified, so no
// turn can be said to have come after a known one.
func TestSourceOnlyNewTurnAfterAKnownOneNeedsTheFollowupWitness(t *testing.T) {
	c, f := newFixture(t)
	c.message = messageQualification(c.selection)
	id, found, err := c.NewTurn(context.Background(), c.selection.Binding, completeRef(), "op-lost")
	if id != "" || found || !errors.Is(err, task.ErrUnknown) || len(f.seen("thread/turns/list")) != 0 {
		t.Fatal(id, found, err)
	}
}

// The message witness is held in memory, so a restart forgets it. A lost start
// is looked for without it, and its own operation ID alone names the turn.
func TestSourceOnlyNewTurnMatchesTheSentIDWithoutTheMessageWitness(t *testing.T) {
	added := map[string]any{"id": "turn-lost", "status": "inProgress"}
	for name, tc := range map[string]struct {
		named any
		found bool
	}{
		"the sent ID":      {named: "op-lost", found: true},
		"another ID":       {named: "op-other"},
		"no ID":            {named: nil},
		"the sent as text": {named: nil},
	} {
		c, f := newFollowupFixture(t)
		turns := []any{added, map[string]any{"id": "turn-exact", "status": "completed"}}
		f.handle = func(q fixtureRequest) (any, bool) {
			switch q.method {
			case "thread/turns/list":
				return map[string]any{"data": turns, "nextCursor": nil}, false
			case "thread/items/list":
				text := "work"
				if name == "the sent as text" {
					text = "op-lost"
				}
				return openedWith(q, userMessage(tc.named, text)), false
			}
			return followupResponse(f, q)
		}
		id, found, err := c.NewTurn(context.Background(), c.selection.Binding, completeRef(), "op-lost")
		if found != tc.found || found != (id == "turn-lost") || !found && id != "" || err != nil {
			t.Fatal(name, id, found, err)
		}
		if len(f.seen("turn/start"))+len(f.seen("turn/steer"))+len(f.seen("turn/interrupt")) != 0 {
			t.Fatal(name, "a read sent an effect")
		}
	}
}

func userMessage(clientID any, text string) map[string]any {
	return map[string]any{"id": "item-user", "type": "userMessage", "clientId": clientID, "content": []any{map[string]any{"type": "text", "text": text, "text_elements": []any{}}}}
}

// openedWith lists the items of the asked turn.
func openedWith(q fixtureRequest, items ...map[string]any) any {
	turnID, _ := str(q.params, "turnId")
	rows := []any{}
	for _, item := range items {
		rows = append(rows, map[string]any{"turnId": turnID, "item": item})
	}
	return map[string]any{"data": rows, "nextCursor": nil}
}

// A turn whose first message does not name the sent one is not the lost start's,
// also when it is the only new one and says the same words.
func TestSourceOnlyNewTurnMustOpenWithTheSentMessageID(t *testing.T) {
	const sent = "lost message"
	agent := map[string]any{"id": "item-agent", "type": "agentMessage", "text": sent}
	unnamed := userMessage(nil, sent)
	delete(unnamed, "clientId")
	cases := map[string]struct {
		items []map[string]any
		one   bool
	}{
		"the sent message":           {items: []map[string]any{userMessage("op-lost", sent)}, one: true},
		"after another kind of item": {items: []map[string]any{agent, userMessage("op-lost", sent)}, one: true},
		"steered afterwards":         {items: []map[string]any{userMessage("op-lost", sent), userMessage("op-steer", "more")}, one: true},
		"given back in another form": {items: []map[string]any{userMessage("op-lost", "context\n"+sent)}, one: true},
		"same words, another ID":     {items: []map[string]any{userMessage("codex-window", sent)}},
		"named only by a later one":  {items: []map[string]any{userMessage("codex-window", sent), userMessage("op-lost", sent)}},
		"no client ID field":         {items: []map[string]any{unnamed}},
		"null client ID":             {items: []map[string]any{userMessage(nil, sent)}},
		"no user message":            {items: []map[string]any{agent}},
		"no item":                    {},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			c, f := newLookupFixture(t)
			f.handle = func(q fixtureRequest) (any, bool) {
				switch q.method {
				case "thread/items/list":
					return openedWith(q, tc.items...), false
				case "thread/turns/list":
					return map[string]any{"data": []any{map[string]any{"id": "turn-lost", "status": "inProgress"}, map[string]any{"id": "turn-exact", "status": "completed"}}, "nextCursor": nil}, false
				}
				return f.response(q)
			}
			want := ""
			if tc.one {
				want = "turn-lost"
			}
			id, found, err := c.NewTurn(context.Background(), c.selection.Binding, completeRef(), "op-lost")
			if id != want || found != tc.one || err != nil {
				t.Fatal(id, found, err)
			}
		})
	}
}

// Without the ID of the send no turn can be called ours, not even one that
// carries none.
func TestSourceOnlyNewTurnWithoutAMessageIDCannotTell(t *testing.T) {
	c, f := newLookupFixture(t)
	id, found, err := c.NewTurn(context.Background(), c.selection.Binding, completeRef(), "")
	if id != "" || found || !errors.Is(err, task.ErrUnknown) || len(f.seen("thread/turns/list")) != 0 {
		t.Fatal(id, found, err)
	}
}

// A read that fails is told apart from a thread that was read and shows no such
// turn: it is an error, never "not found".
func TestSourceOnlyNewTurnThatCannotBeReadIsAnError(t *testing.T) {
	turns := map[string]any{"data": []any{map[string]any{"id": "turn-lost", "status": "inProgress"}, map[string]any{"id": "turn-exact", "status": "completed"}}, "nextCursor": nil}
	agent := map[string]any{"turnId": "turn-lost", "item": map[string]any{"id": "item-agent", "type": "agentMessage", "text": "no user message here"}}
	cases := map[string]struct {
		method string
		reply  any
		drop   bool
	}{
		"client ID not a string":     {method: "thread/items/list", reply: map[string]any{"data": []any{map[string]any{"turnId": "turn-lost", "item": userMessage(7, "")}}, "nextCursor": nil}},
		"membership lost":            {method: "thread/read", drop: true},
		"another thread":             {method: "thread/read", reply: map[string]any{"thread": map[string]any{"id": "thread-other"}}},
		"turns lost":                 {method: "thread/turns/list", drop: true},
		"turns without rows":         {method: "thread/turns/list", reply: map[string]any{"nextCursor": nil}},
		"turns without a cursor":     {method: "thread/turns/list", reply: map[string]any{"data": turns["data"]}},
		"items lost":                 {method: "thread/items/list", drop: true},
		"items without rows":         {method: "thread/items/list", reply: map[string]any{"nextCursor": nil}},
		"items without a cursor":     {method: "thread/items/list", reply: map[string]any{"data": []any{agent}}},
		"items of another turn":      {method: "thread/items/list", reply: map[string]any{"data": []any{map[string]any{"turnId": "turn-exact", "item": userMessage("op-lost", "")}}, "nextCursor": nil}},
		"user message not yet paged": {method: "thread/items/list", reply: map[string]any{"data": []any{agent}, "nextCursor": "more"}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			c, f := newLookupFixture(t)
			f.handle = func(q fixtureRequest) (any, bool) {
				switch {
				case q.method == tc.method:
					return tc.reply, tc.drop
				case q.method == "thread/turns/list":
					return turns, false
				case q.method == "thread/items/list":
					return openedWith(q, userMessage("op-lost", "lost message")), false
				}
				return f.response(q)
			}
			id, found, err := c.NewTurn(context.Background(), c.selection.Binding, completeRef(), "op-lost")
			if id != "" || found || !errors.Is(err, task.ErrUnknown) || len(f.seen(tc.method)) == 0 {
				t.Fatal(id, found, err)
			}
		})
	}
	t.Run("caller gone", func(t *testing.T) {
		c, _ := newLookupFixture(t)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if id, found, err := c.NewTurn(ctx, c.selection.Binding, completeRef(), "op-lost"); id != "" || found || !errors.Is(err, task.ErrUnknown) {
			t.Fatal(id, found, err)
		}
	})
}

// A steer of a handed off task is named as its start is, and only where the ID
// is proven to come back. A delegation's steer is sent as ever.
func TestSourceOnlyOnlyAProvenHandedOffSteerNamesItsMessage(t *testing.T) {
	const steer = `{%s"expectedTurnId":"turn-exact","input":[{"text":"source-only bounded request","type":"text"}],"threadId":"thread-exact"}`
	for _, handed := range []bool{false, true} {
		for _, proven := range []bool{false, true} {
			c, f := newMessageFixture(t)
			if proven {
				c.message = messageQualification(c.selection)
			}
			d := messageDispatch(c.selection, "op-steer")
			named := ""
			if handed {
				d.Intent.Parent = task.Parent{}
				if proven {
					named = `"clientUserMessageId":"op-steer",`
				}
			}
			r, err := c.Dispatch(context.Background(), d, func(task.Reference) error { return nil })
			if err != nil || r.State != task.Known || len(f.seen("turn/steer")) != 1 {
				t.Fatal(handed, proven, r, err)
			}
			raw, err := json.Marshal(f.seen("turn/steer")[0].params)
			if err != nil || string(raw) != fmt.Sprintf(steer, named) {
				t.Fatal(handed, proven, string(raw), err)
			}
		}
	}
}

// turnItems serves the pages of one turn's items, in order, and repeats the last.
func turnItems(f *pipeFixture, pages ...any) {
	served := 0
	f.handle = func(q fixtureRequest) (any, bool) {
		if q.method != "thread/items/list" {
			return f.response(q)
		}
		page := pages[min(served, len(pages)-1)]
		served++
		return page, false
	}
}

func itemPage(next any, items ...map[string]any) any {
	rows := []any{}
	for _, item := range items {
		rows = append(rows, map[string]any{"turnId": "turn-exact", "item": item})
	}
	return map[string]any{"data": rows, "nextCursor": next}
}

func TestSourceOnlySteeredReadsTheWholeTurn(t *testing.T) {
	agent := map[string]any{"id": "item-agent", "type": "agentMessage", "text": "op-steer"}
	opening, other, sent := userMessage("op-start", "start"), userMessage(nil, "owner"), userMessage("op-steer", "more")
	cases := map[string]struct {
		pages []any
		found bool
		reads int
	}{
		"among the first items": {pages: []any{itemPage(nil, opening, agent, sent)}, found: true, reads: 1},
		"on a later page":       {pages: []any{itemPage("two", opening, agent), itemPage("three", other), itemPage(nil, sent)}, found: true, reads: 3},
		"before the end":        {pages: []any{itemPage("two", sent)}, found: true, reads: 1},
		"not in the turn":       {pages: []any{itemPage("two", opening, other), itemPage(nil, agent)}, reads: 2},
		"an empty turn":         {pages: []any{itemPage(nil)}, reads: 1},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			c, f := newLookupFixture(t)
			turnItems(f, tc.pages...)
			found, err := c.Steered(context.Background(), c.selection.Binding, completeRef(), "op-steer")
			if found != tc.found || err != nil || len(f.seen("thread/items/list")) != tc.reads {
				t.Fatal(found, err, len(f.seen("thread/items/list")))
			}
			if len(f.seen("turn/start"))+len(f.seen("turn/steer"))+len(f.seen("turn/interrupt")) != 0 {
				t.Fatal("a read sent an effect")
			}
		})
	}
}

// A read that failed or was cut short is never "no message".
func TestSourceOnlySteeredThatDidNotReadTheTurnIsAnError(t *testing.T) {
	agent := map[string]any{"id": "item-agent", "type": "agentMessage", "text": "work"}
	cases := map[string]struct {
		method string
		reply  any
		drop   bool
		later  any
	}{
		"membership lost":        {method: "thread/read", drop: true},
		"another thread":         {method: "thread/read", reply: map[string]any{"thread": map[string]any{"id": "thread-other"}}},
		"items lost":             {method: "thread/items/list", drop: true},
		"items without rows":     {method: "thread/items/list", reply: map[string]any{"nextCursor": nil}},
		"items without a cursor": {method: "thread/items/list", reply: map[string]any{"data": []any{}}},
		"items of another turn":  {method: "thread/items/list", reply: openedWith(fixtureRequest{params: map[string]json.RawMessage{"turnId": json.RawMessage(`"turn-other"`)}}, userMessage("op-steer", ""))},
		"client ID not a string": {method: "thread/items/list", reply: itemPage(nil, userMessage(7, ""))},
		"a cursor that repeats":  {method: "thread/items/list", reply: itemPage("again", agent)},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			c, f := newLookupFixture(t)
			f.handle = func(q fixtureRequest) (any, bool) {
				switch {
				case q.method == tc.method:
					return tc.reply, tc.drop
				case q.method == "thread/items/list":
					return itemPage(nil, userMessage("op-steer", "more")), false
				}
				return f.response(q)
			}
			found, err := c.Steered(context.Background(), c.selection.Binding, completeRef(), "op-steer")
			if found || !errors.Is(err, task.ErrUnknown) || len(f.seen(tc.method)) == 0 {
				t.Fatal(found, err)
			}
		})
	}
	// The bound read without a failure is all there will ever be of the turn.
	t.Run("longer than the bound", func(t *testing.T) {
		c, f := newLookupFixture(t)
		page := 0
		f.handle = func(q fixtureRequest) (any, bool) {
			if q.method != "thread/items/list" {
				return f.response(q)
			}
			page++
			return itemPage(fmt.Sprint("page-", page), agent), false
		}
		found, err := c.Steered(context.Background(), c.selection.Binding, completeRef(), "op-steer")
		if found || err != nil || len(f.seen("thread/items/list")) != evidencePageCount {
			t.Fatal(found, err, len(f.seen("thread/items/list")))
		}
		for _, q := range f.seen("thread/items/list") {
			if string(q.params["limit"]) != strconv.Itoa(evidencePageLimit) {
				t.Fatal("items asked for", string(q.params["limit"]))
			}
		}
	})
}

// Without the message witness nothing is read. A Codex that was measured and
// lacks it keeps no IDs; of one that was not measured that is not known.
func TestSourceOnlySteeredNeedsTheMessageWitness(t *testing.T) {
	for measured, want := range map[bool]error{true: task.ErrUnsupported, false: task.ErrUnknown} {
		c, f := newFollowupFixture(t)
		c.measured = measured
		found, err := c.Steered(context.Background(), c.selection.Binding, completeRef(), "op-steer")
		if found || !errors.Is(err, want) || len(f.requests) != 0 {
			t.Fatal(measured, found, err, len(f.requests))
		}
	}
}

func messageQualification(s Selection) MessageQualification {
	return MessageQualification{Selection: s, Witness: MessageSchemaWitness{Kind: MessageSchemaKind, Protocol: s.Protocol, BaseSchemaSHA256: s.SchemaSHA256, SchemaSHA256: strings.Repeat("9", 64)}}
}

// Only the start of a handed off task names its message, and only it needs the
// proof that the ID comes back. Without that proof a Chat delegation is sent as
// ever and a handed off task is sent nothing. What a delegation sends is pinned
// byte for byte, with the proof and without it.
func TestSourceOnlyOnlyHandedOffStartsNeedAndNameTheirMessage(t *testing.T) {
	const (
		thread = `{"allowProviderModelFallback":false,"approvalPolicy":"never","cwd":"/fixture/writer","ephemeral":false,"model":"fixture-model","projectId":"saved-project","sandbox":"workspace-write"}`
		turn   = `{"approvalPolicy":"never",%s"cwd":"/fixture/writer","effort":"high","input":[{"text":"source-only bounded request","type":"text"}],"model":"fixture-model","sandboxPolicy":{"excludeSlashTmp":true,"excludeTmpdirEnvVar":true,"networkAccess":false,"type":"workspaceWrite","writableRoots":["/fixture/writer"]},"threadId":"thread-exact"}`
	)
	sent := func(t *testing.T, f *pipeFixture, method string) string {
		t.Helper()
		requests := f.seen(method)
		if len(requests) != 1 {
			t.Fatal(method, len(requests))
		}
		raw, err := json.Marshal(requests[0].params)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	for _, handed := range []bool{false, true} {
		for _, proven := range []bool{false, true} {
			for _, action := range []task.Action{task.Create, task.Continue} {
				t.Run(fmt.Sprintf("%s handed %t proven %t", action, handed, proven), func(t *testing.T) {
					c, f := newFixture(t)
					d := dispatch(c.selection, "op-send")
					if action == task.Continue {
						c, f = newFollowupFixture(t)
						d = followupDispatch(c.selection, "op-send")
					}
					if proven {
						c.message = messageQualification(c.selection)
					}
					named := ""
					if handed {
						d.Intent.Parent = task.Parent{}
						d.Intent.Admission = task.AdmissionBinding{OwnerID: "owner", SessionID: "session", TaskID: d.Intent.TaskID, TaskEpoch: 2, ParticipantID: "participant", TurnID: "farol-turn"}
						named = `"clientUserMessageId":"op-send",`
					}
					r, err := c.Dispatch(context.Background(), d, func(task.Reference) error { return nil })
					if handed && !proven {
						if err != nil || r.State != task.Rejected || r.Code != "TASK_CONTROL_NOT_QUALIFIED" || len(f.requests) != 0 {
							t.Fatal(r, err, len(f.requests))
						}
						return
					}
					if err != nil || r.State != task.Known {
						t.Fatal(r, err)
					}
					if got, want := sent(t, f, "turn/start"), fmt.Sprintf(turn, named); got != want {
						t.Fatal(got)
					}
					if action == task.Create {
						if got := sent(t, f, "thread/start"); got != thread {
							t.Fatal(got)
						}
					}
				})
			}
		}
	}
}

func TestSourceOnlyMessageQualificationBindsWholeSelection(t *testing.T) {
	s := testSelection()
	options := func(q MessageQualification) Options {
		return Options{Selection: s, Message: q, Boundary: &pipeFixture{selection: s}, Now: time.Now, Recheck: func(context.Context, task.Binding) error { return nil }}
	}
	if _, err := New(options(messageQualification(s))); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*MessageQualification){
		"selection":   func(q *MessageQualification) { q.Selection.ExpiresAt = q.Selection.ExpiresAt.Add(time.Second) },
		"kind":        func(q *MessageQualification) { q.Witness.Kind = FollowupSchemaKind },
		"baseline":    func(q *MessageQualification) { q.Witness.BaseSchemaSHA256 = strings.Repeat("e", 64) },
		"same-digest": func(q *MessageQualification) { q.Witness.SchemaSHA256 = q.Witness.BaseSchemaSHA256 },
	} {
		t.Run(name, func(t *testing.T) {
			q := messageQualification(s)
			change(&q)
			if c, err := New(options(q)); c != nil || !errors.Is(err, task.ErrInvalid) {
				t.Fatal("unbound message grant accepted", err)
			}
		})
	}
}

// A page too large for the transport ends the connection, and no look reads past
// it: it is the bound of the search, as it is of Observe.
func TestSourceOnlySteeredTakesAnOversizedPageAsItsBound(t *testing.T) {
	c, f := newLookupFixture(t)
	answer := map[string]any{"id": "item-final", "type": "agentMessage", "phase": "final_answer", "text": strings.Repeat("x", maxMessageBytes)}
	turnItems(f, itemPage("two", userMessage("op-start", "start")), itemPage(nil, answer))
	found, err := c.Steered(context.Background(), c.selection.Binding, completeRef(), "op-steer")
	if found || err != nil || len(f.seen("thread/items/list")) != 2 {
		t.Fatal(found, err, len(f.seen("thread/items/list")))
	}
}

// Paging stops while there is time left to check what was read, and a look that
// had a fair window takes that as its bound. One with less says nothing: a later
// look with more time would read further.
func TestSourceOnlySteeredStopsPagingBeforeItsTimeIsOver(t *testing.T) {
	agent := map[string]any{"id": "item-agent", "type": "agentMessage", "text": "work"}
	for name, tc := range map[string]struct {
		window time.Duration
		want   error
	}{
		"a fair window": {window: 6 * time.Second},
		"a short one":   {window: 2 * time.Second, want: task.ErrUnknown},
	} {
		t.Run(name, func(t *testing.T) {
			c, f := newLookupFixture(t)
			page := 0
			f.handle = func(q fixtureRequest) (any, bool) {
				if q.method != "thread/items/list" {
					return f.response(q)
				}
				time.Sleep(300 * time.Millisecond)
				page++
				return itemPage(fmt.Sprint("page-", page), agent), false
			}
			ctx, cancel := context.WithTimeout(context.Background(), tc.window)
			defer cancel()
			found, err := c.Steered(ctx, c.selection.Binding, completeRef(), "op-steer")
			read := len(f.seen("thread/items/list"))
			if found || !errors.Is(err, tc.want) || read == 0 || read >= evidencePageCount {
				t.Fatal(found, err, read)
			}
		})
	}
}
