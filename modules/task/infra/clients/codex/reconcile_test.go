package codex

import (
	"context"
	"testing"

	"github.com/legrch/farol/modules/task/app/ports/client"
	task "github.com/legrch/farol/modules/task/domain/task"
)

func TestSourceOnlyNewTurnNamesExactlyOneOrCannotTell(t *testing.T) {
	row := func(id, status string) any { return map[string]any{"id": id, "status": status} }
	parent, added := row("turn-exact", "completed"), row("turn-lost", "inProgress")
	cases := map[string]struct {
		known, more bool
		rows        []any
		want        string
	}{
		"one after the known turn":        {known: true, rows: []any{added, parent}, want: "turn-lost"},
		"older history past the known":    {known: true, more: true, rows: []any{added, parent}, want: "turn-lost"},
		"only turn of an empty thread":    {rows: []any{added}, want: "turn-lost"},
		"nothing after the known turn":    {known: true, rows: []any{parent}},
		"known turn not reached":          {known: true, more: true, rows: []any{added, row("turn-other", "completed")}},
		"known turn still running":        {known: true, rows: []any{added, row("turn-exact", "inProgress")}},
		"known turn listed twice":         {known: true, rows: []any{parent, parent}},
		"unrecognized status":             {known: true, rows: []any{row("turn-lost", "queued"), parent}},
		"malformed row":                   {known: true, rows: []any{"turn-lost", parent}},
		"empty thread":                    {rows: []any{}},
		"two turns of an empty thread":    {rows: []any{added, parent}},
		"more turns than the empty reach": {more: true, rows: []any{added}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			c, f := newFollowupFixture(t)
			f.handle = func(q fixtureRequest) (any, bool) {
				if q.method == "thread/items/list" {
					return openedWith(q, userMessage("lost message")), false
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
			want := client.NewTurn{Answer: client.NewTurnUnknown}
			if tc.want != "" {
				want = client.NewTurn{Answer: client.OneNewTurn, TurnID: tc.want}
			}
			if got := c.NewTurn(context.Background(), c.selection.Binding, known, sentLost); got != want {
				t.Fatal(got)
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
	if got := c.NewTurn(context.Background(), c.selection.Binding, completeRef(), sentLost); got != (client.NewTurn{Answer: client.NewTurnUnknown}) || len(f.seen("thread/turns/list")) != 0 {
		t.Fatal(got)
	}
}

func sentLost(text string) bool { return text == "lost message" }

func userMessage(text string) map[string]any {
	return map[string]any{"id": "item-user", "type": "userMessage", "content": []any{map[string]any{"type": "text", "text": text, "text_elements": []any{}}}}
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

// A turn that does not open with the sent message is not the lost start's, also
// when it is the only new one.
func TestSourceOnlyNewTurnMustOpenWithTheSentMessage(t *testing.T) {
	text := func(value string) map[string]any { return map[string]any{"type": "text", "text": value} }
	user := func(content ...any) map[string]any {
		return map[string]any{"id": "item-user", "type": "userMessage", "content": content}
	}
	agent := map[string]any{"id": "item-agent", "type": "agentMessage", "text": "lost message"}
	panics := func(string) bool { panic("fixture") }
	cases := map[string]struct {
		items []map[string]any
		sent  func(string) bool
		one   bool
	}{
		"the sent message":           {items: []map[string]any{userMessage("lost message")}, one: true},
		"after another kind of item": {items: []map[string]any{agent, user(text("lost message"))}, one: true},
		"steered afterwards":         {items: []map[string]any{userMessage("lost message"), userMessage("by hand")}, one: true},
		"typed by hand":              {items: []map[string]any{userMessage("by hand")}},
		"sent only by a later steer": {items: []map[string]any{userMessage("by hand"), userMessage("lost message")}},
		"no user message":            {items: []map[string]any{agent}},
		"no item":                    {},
		"prefixed":                   {items: []map[string]any{userMessage("context\nlost message")}},
		"trimmed or padded":          {items: []map[string]any{userMessage("lost message\n")}},
		"split in two parts":         {items: []map[string]any{user(text("lost "), text("message"))}},
		"second part":                {items: []map[string]any{user(text("lost message"), map[string]any{"type": "image", "url": "https://fixture.invalid/i"})}},
		"not a text":                 {items: []map[string]any{user(map[string]any{"type": "mention", "text": "lost message"})}},
		"marked spans":               {items: []map[string]any{user(map[string]any{"type": "text", "text": "lost message", "text_elements": []any{map[string]any{}}})}},
		"comparison that panics":     {items: []map[string]any{userMessage("lost message")}, sent: panics},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			c, f := newFollowupFixture(t)
			f.handle = func(q fixtureRequest) (any, bool) {
				switch q.method {
				case "thread/items/list":
					return openedWith(q, tc.items...), false
				case "thread/turns/list":
					return map[string]any{"data": []any{map[string]any{"id": "turn-lost", "status": "inProgress"}, map[string]any{"id": "turn-exact", "status": "completed"}}, "nextCursor": nil}, false
				}
				return f.response(q)
			}
			sent := tc.sent
			if sent == nil {
				sent = sentLost
			}
			want := client.NewTurn{Answer: client.NewTurnUnknown}
			if tc.one {
				want = client.NewTurn{Answer: client.OneNewTurn, TurnID: "turn-lost"}
			}
			if got := c.NewTurn(context.Background(), c.selection.Binding, completeRef(), sent); got != want {
				t.Fatal(got)
			}
		})
	}
}

// Without the comparison no turn can be called ours.
func TestSourceOnlyNewTurnWithoutAComparisonCannotTell(t *testing.T) {
	c, f := newFollowupFixture(t)
	if got := c.NewTurn(context.Background(), c.selection.Binding, completeRef(), nil); got != (client.NewTurn{Answer: client.NewTurnUnknown}) || len(f.seen("thread/turns/list")) != 0 {
		t.Fatal(got)
	}
}
