package codex

import (
	"context"
	"encoding/json"
	"fmt"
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
			want := client.NewTurn{Answer: client.NewTurnUnknown}
			if tc.want != "" {
				want = client.NewTurn{Answer: client.OneNewTurn, TurnID: tc.want}
			}
			if got := c.NewTurn(context.Background(), c.selection.Binding, known, "op-lost"); got != want {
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
	if got := c.NewTurn(context.Background(), c.selection.Binding, completeRef(), "op-lost"); got != (client.NewTurn{Answer: client.NewTurnUnknown}) || len(f.seen("thread/turns/list")) != 0 {
		t.Fatal(got)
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
		"client ID not a string":     {items: []map[string]any{userMessage(7, sent)}},
		"no user message":            {items: []map[string]any{agent}},
		"no item":                    {},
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
			want := client.NewTurn{Answer: client.NewTurnUnknown}
			if tc.one {
				want = client.NewTurn{Answer: client.OneNewTurn, TurnID: "turn-lost"}
			}
			if got := c.NewTurn(context.Background(), c.selection.Binding, completeRef(), "op-lost"); got != want {
				t.Fatal(got)
			}
		})
	}
}

// Without the ID of the send no turn can be called ours, not even one that
// carries none.
func TestSourceOnlyNewTurnWithoutAMessageIDCannotTell(t *testing.T) {
	c, f := newFollowupFixture(t)
	if got := c.NewTurn(context.Background(), c.selection.Binding, completeRef(), ""); got != (client.NewTurn{Answer: client.NewTurnUnknown}) || len(f.seen("thread/turns/list")) != 0 {
		t.Fatal(got)
	}
}

// Only the start of a handed off task names its message. What a Chat delegation
// sends is pinned byte for byte.
func TestSourceOnlyOnlyHandedOffStartsNameTheirMessage(t *testing.T) {
	const (
		thread = `{"allowProviderModelFallback":false,"approvalPolicy":"never","cwd":"/fixture/writer","ephemeral":false,"model":"fixture-model","projectId":"saved-project","sandbox":"workspace-write"}`
		turn   = `{"approvalPolicy":"never",%s"cwd":"/fixture/writer","effort":"high","input":[{"text":"source-only bounded request","type":"text"}],"model":"fixture-model","sandboxPolicy":{"networkAccess":false,"type":"workspaceWrite","writableRoots":["/fixture/writer"]},"threadId":"thread-exact"}`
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
		for _, action := range []task.Action{task.Create, task.Continue} {
			t.Run(fmt.Sprintf("%s handed %t", action, handed), func(t *testing.T) {
				c, f := newFixture(t)
				d := dispatch(c.selection, "op-send")
				if action == task.Continue {
					c, f = newFollowupFixture(t)
					d = followupDispatch(c.selection, "op-send")
				}
				named := ""
				if handed {
					d.Intent.Parent = task.Parent{}
					d.Intent.Admission = task.AdmissionBinding{OwnerID: "owner", SessionID: "session", TaskID: d.Intent.TaskID, TaskEpoch: 2, ParticipantID: "participant", TurnID: "farol-turn"}
					named = `"clientUserMessageId":"op-send",`
				}
				if r, err := c.Dispatch(context.Background(), d, func(task.Reference) error { return nil }); err != nil || r.State != task.Known {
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
