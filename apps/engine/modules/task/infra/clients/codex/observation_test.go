package codex

import (
	"context"
	"strconv"
	"testing"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	catalogueclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/catalogue"
)

// What reads a delegated turn asks for its items as ever. Only a
// handed off task, which alone has the message proof, asks few at a time. Both
// read to the same number of items.
func TestSourceOnlyAsksFewItemsOnlyForAHandedOffTurn(t *testing.T) {
	const items = catalogueclient.MaxPages * catalogueclient.PageSize
	for name, tc := range map[string]struct {
		proven bool
		limit  int
		calls  int
	}{
		"a delegated turn":  {limit: catalogueclient.PageSize, calls: catalogueclient.MaxPages},
		"a handed off turn": {proven: true, limit: evidencePageLimit, calls: evidencePageCount},
	} {
		t.Run(name, func(t *testing.T) {
			c, f := newFixture(t)
			if tc.proven {
				c.message = messageQualification(c.selection)
			}
			served := 0
			f.handle = func(q fixtureRequest) (any, bool) {
				if q.method != "thread/items/list" {
					return f.response(q)
				}
				limit, err := strconv.Atoi(string(q.params["limit"]))
				if err != nil || limit != tc.limit {
					return nil, true
				}
				rows := []any{}
				for ; len(rows) < limit && served < items; served++ {
					item := map[string]any{
						"id":   "item-" + strconv.Itoa(served),
						"type": "reasoning",
					}
					if served == items-1 {
						item = map[string]any{
							"id":    "final",
							"type":  "agentMessage",
							"phase": "final_answer",
							"text":  "done",
						}
					}
					rows = append(rows, map[string]any{
						"turnId": "turn-exact",
						"item":   item,
					})
				}
				var next any
				if served < items {
					next = "from-" + strconv.Itoa(served)
				}
				return map[string]any{
					"data":       rows,
					"nextCursor": next,
				}, false
			}
			started := time.Now()
			seen, err := c.observe(context.Background(), c.selection.Binding, completeRef(), true)
			read := len(f.seen("thread/items/list"))
			t.Logf("%d items in %d calls of %d, %s", items, read, tc.limit, time.Since(started))
			if err != nil || seen.Result != "done" || seen.Unreadable || read != tc.calls {
				t.Fatal(seen, err, read)
			}
		})
	}
}

func TestShortPagingBudgetLeavesFinalAnswerForAnotherObservation(t *testing.T) {
	c, f := newFixture(t)
	c.message = messageQualification(c.selection)
	short, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	deadline, _ := short.Deadline()
	first := true
	f.handle = func(q fixtureRequest) (any, bool) {
		if q.method == "thread/items/list" && string(q.params["cursor"]) == "null" {
			if first {
				first = false
				// Return inside the reserve left for membership checks.
				time.Sleep(time.Until(deadline.Add(-time.Second)))
			}
			return map[string]any{
				"data":       []any{},
				"nextCursor": "final",
			}, false
		}
		return f.response(q)
	}
	if seen, err := c.Observe(short, clientport.ObserveParams{
		Binding: c.selection.Binding,
		At:      completeRef(),
	}); err != domain.ErrUnknown || seen.Lifecycle.Terminal() || seen.Unreadable {
		t.Fatalf("short read settled the turn: %+v %v", seen, err)
	}
	seen, err := c.Observe(t.Context(), clientport.ObserveParams{
		Binding: c.selection.Binding,
		At:      completeRef(),
	})
	if err != nil || seen.Lifecycle != task.Completed || seen.Result != "source-only final" || len(f.seen("thread/items/list")) != 3 {
		t.Fatal(seen, err)
	}
}
