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
			if got := c.NewTurn(context.Background(), c.selection.Binding, known); got != want {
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
	if got := c.NewTurn(context.Background(), c.selection.Binding, completeRef()); got != (client.NewTurn{Answer: client.NewTurnUnknown}) || len(f.seen("thread/turns/list")) != 0 {
		t.Fatal(got)
	}
}
