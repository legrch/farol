package codex

import (
	"context"
	"errors"
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestSourceOnlyNewTurnNamesExactlyOneOrCannotTell(t *testing.T) {
	row := func(id, status string) any {
		return map[string]any{
			"id":     id,
			"status": status,
		}
	}
	parent, added := row("turn-exact", "completed"), row("turn-lost", "inProgress")
	cases := map[string]struct {
		known  bool
		more   bool
		rows   []any
		want   string
		unread bool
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
				return map[string]any{
					"data":       tc.rows,
					"nextCursor": next,
				}, false
			}
			known := task.Reference{ThreadID: "thread-exact"}
			if tc.known {
				known = completeRef()
			}
			match, err := c.FindNewTurn(context.Background(), clientport.FindNewTurnParams{
				Binding:   c.selection.Binding,
				Known:     known,
				MessageID: "op-lost",
			})
			found := match != nil
			var id string
			if found {
				id = *match
			}
			if id != tc.want || found != (tc.want != "") || errors.Is(err, domain.ErrUnknown) != tc.unread || (err != nil) != tc.unread {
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
	match, err := c.FindNewTurn(context.Background(), clientport.FindNewTurnParams{
		Binding:   c.selection.Binding,
		Known:     completeRef(),
		MessageID: "op-lost",
	})
	found := match != nil
	var id string
	if found {
		id = *match
	}
	if id != "" || found || !errors.Is(err, domain.ErrUnknown) || len(f.seen("thread/turns/list")) != 0 {
		t.Fatal(id, found, err)
	}
}

// The message witness is held in memory, so a restart forgets it. A lost start
// is looked for without it, and its own operation ID alone names the turn.
func TestSourceOnlyNewTurnMatchesTheSentIDWithoutTheMessageWitness(t *testing.T) {
	added := map[string]any{
		"id":     "turn-lost",
		"status": "inProgress",
	}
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
				return map[string]any{
					"data":       turns,
					"nextCursor": nil,
				}, false
			case "thread/items/list":
				text := "work"
				if name == "the sent as text" {
					text = "op-lost"
				}
				return openedWith(q, userMessage(tc.named, text)), false
			}
			return followupResponse(f, q)
		}
		match, err := c.FindNewTurn(context.Background(), clientport.FindNewTurnParams{
			Binding:   c.selection.Binding,
			Known:     completeRef(),
			MessageID: "op-lost",
		})
		found := match != nil
		var id string
		if found {
			id = *match
		}
		if found != tc.found || found != (id == "turn-lost") || !found && id != "" || err != nil {
			t.Fatal(name, id, found, err)
		}
		if len(f.seen("turn/start"))+len(f.seen("turn/steer"))+len(f.seen("turn/interrupt")) != 0 {
			t.Fatal(name, "a read sent an effect")
		}
	}
}

// A turn whose first message does not name the sent one is not the lost start's,
// also when it is the only new one and says the same words.
func TestSourceOnlyNewTurnMustOpenWithTheSentMessageID(t *testing.T) {
	const sent = "lost message"
	agent := map[string]any{
		"id":   "item-agent",
		"type": "agentMessage",
		"text": sent,
	}
	unnamed := userMessage(nil, sent)
	delete(unnamed, "clientId")
	cases := map[string]struct {
		items []map[string]any
		one   bool
	}{
		"the sent message":           {items: []map[string]any{userMessage("op-lost", sent)}, one: true},
		"after another kind of item": {items: []map[string]any{agent, userMessage("op-lost", sent)}, one: true},
		"steered afterwards": {
			items: []map[string]any{userMessage("op-lost", sent), userMessage("op-steer", "more")},
			one:   true,
		},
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
					return map[string]any{
						"data": []any{map[string]any{
							"id":     "turn-lost",
							"status": "inProgress",
						}, map[string]any{
							"id":     "turn-exact",
							"status": "completed",
						}},
						"nextCursor": nil,
					}, false
				}
				return f.response(q)
			}
			want := ""
			if tc.one {
				want = "turn-lost"
			}
			match, err := c.FindNewTurn(context.Background(), clientport.FindNewTurnParams{
				Binding:   c.selection.Binding,
				Known:     completeRef(),
				MessageID: "op-lost",
			})
			found := match != nil
			var id string
			if found {
				id = *match
			}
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
	match, err := c.FindNewTurn(context.Background(), clientport.FindNewTurnParams{
		Binding:   c.selection.Binding,
		Known:     completeRef(),
		MessageID: "",
	})
	found := match != nil
	var id string
	if found {
		id = *match
	}
	if id != "" || found || !errors.Is(err, domain.ErrUnknown) || len(f.seen("thread/turns/list")) != 0 {
		t.Fatal(id, found, err)
	}
}

// A read that fails is told apart from a thread that was read and shows no such
// turn: it is an error, never "not found".
func TestSourceOnlyNewTurnThatCannotBeReadIsAnError(t *testing.T) {
	turns := map[string]any{
		"data": []any{map[string]any{
			"id":     "turn-lost",
			"status": "inProgress",
		}, map[string]any{
			"id":     "turn-exact",
			"status": "completed",
		}},
		"nextCursor": nil,
	}
	agent := map[string]any{
		"turnId": "turn-lost",
		"item": map[string]any{
			"id":   "item-agent",
			"type": "agentMessage",
			"text": "no user message here",
		},
	}
	cases := map[string]struct {
		method string
		reply  any
		drop   bool
	}{
		"client ID not a string": {
			method: "thread/items/list",
			reply: map[string]any{
				"data": []any{map[string]any{
					"turnId": "turn-lost",
					"item":   userMessage(7, ""),
				}},
				"nextCursor": nil,
			},
		},
		"membership lost": {method: "thread/read", drop: true},
		"another thread": {
			method: "thread/read",
			reply:  map[string]any{"thread": map[string]any{"id": "thread-other"}},
		},
		"turns lost":             {method: "thread/turns/list", drop: true},
		"turns without rows":     {method: "thread/turns/list", reply: map[string]any{"nextCursor": nil}},
		"turns without a cursor": {method: "thread/turns/list", reply: map[string]any{"data": turns["data"]}},
		"items lost":             {method: "thread/items/list", drop: true},
		"items without rows":     {method: "thread/items/list", reply: map[string]any{"nextCursor": nil}},
		"items without a cursor": {method: "thread/items/list", reply: map[string]any{"data": []any{agent}}},
		"items of another turn": {
			method: "thread/items/list",
			reply: map[string]any{
				"data": []any{map[string]any{
					"turnId": "turn-exact",
					"item":   userMessage("op-lost", ""),
				}},
				"nextCursor": nil,
			},
		},
		"user message not yet paged": {
			method: "thread/items/list",
			reply: map[string]any{
				"data":       []any{agent},
				"nextCursor": "more",
			},
		},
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
			match, err := c.FindNewTurn(context.Background(), clientport.FindNewTurnParams{
				Binding:   c.selection.Binding,
				Known:     completeRef(),
				MessageID: "op-lost",
			})
			found := match != nil
			var id string
			if found {
				id = *match
			}
			if id != "" || found || !errors.Is(err, domain.ErrUnknown) || len(f.seen(tc.method)) == 0 {
				t.Fatal(id, found, err)
			}
		})
	}
	t.Run("caller gone", func(t *testing.T) {
		c, _ := newLookupFixture(t)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if id, err := c.FindNewTurn(ctx, clientport.FindNewTurnParams{
			Binding:   c.selection.Binding,
			Known:     completeRef(),
			MessageID: "op-lost",
		}); id != nil || !errors.Is(err, domain.ErrUnknown) {
			t.Fatal(id, err)
		}
	})
}
