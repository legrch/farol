package codex

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	task "github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestSourceOnlyObserveExactAndUniqueTerminal(t *testing.T) {
	// A completed turn that gives no one final answer within the client's bounds
	// has ended all the same.
	unreadable := map[string]bool{"no-final": true, "duplicate-final": true, "non-final": true, "oversized-result": true, "oversized-page": true, "unending-items": true, "deferred-final": true}
	for _, mode := range []string{"running", "failed", "interrupted", "wrong-thread", "wrong-model", "missing-turn", "duplicate-turn-across-pages", "unknown-turn-status", "no-final", "duplicate-final", "wrong-item-turn", "non-final", "cursor-cycle", "trailing-json", "text-not-a-string", "oversized-result", "oversized-page", "unending-items", "deferred-final"} {
		t.Run(mode, func(t *testing.T) {
			c, f := newFixture(t)
			// As a handed off task reads: few items at a time.
			c.message = messageQualification(c.selection)
			turnPages, itemPages := 0, 0
			f.handle = func(q fixtureRequest) (any, bool) {
				v, drop := f.response(q)
				m, _ := v.(map[string]any)
				if q.method == "thread/read" {
					switch mode {
					case "wrong-thread":
						m["thread"].(map[string]any)["id"] = "other-thread"
					case "wrong-model":
						m["thread"].(map[string]any)["model"] = "other-model"
					}
				}
				if q.method == "thread/turns/list" {
					rows := m["data"].([]any)
					row := rows[0].(map[string]any)
					switch mode {
					case "running":
						row["status"] = "inProgress"
					case "failed":
						row["status"] = "failed"
					case "interrupted":
						row["status"] = "interrupted"
					case "missing-turn":
						row["id"] = "other-turn"
					case "unknown-turn-status":
						row["status"] = "queued"
					case "duplicate-turn-across-pages":
						turnPages++
						if turnPages == 1 {
							m["nextCursor"] = "page-two"
						}
					case "cursor-cycle":
						row["id"] = "other-turn-" + string(rune('0'+turnPages))
						turnPages++
						m["nextCursor"] = "repeat"
					}
				}
				if q.method == "thread/items/list" {
					rows := m["data"].([]any)
					row := rows[0].(map[string]any)
					item := row["item"].(map[string]any)
					switch mode {
					case "no-final":
						m["data"] = []any{}
					case "duplicate-final":
						m["data"] = append(rows, map[string]any{"turnId": "turn-exact", "item": map[string]any{"id": "second-final", "type": "agentMessage", "phase": "final_answer", "text": "ambiguous"}})
					case "wrong-item-turn":
						row["turnId"] = "other-turn"
					case "non-final":
						item["phase"] = "commentary"
					case "trailing-json":
						return json.RawMessage(`{} {}`), false
					case "oversized-result":
						item["text"] = strings.Repeat("x", maxResultBytes+1)
					case "deferred-final":
						row["outputDeferred"] = true
					case "text-not-a-string":
						item["text"] = 7
					case "oversized-page":
						item["text"] = strings.Repeat("x", maxMessageBytes)
					case "unending-items":
						itemPages++
						page := strconv.Itoa(itemPages)
						row["item"] = map[string]any{"id": "item-" + page, "type": "reasoning"}
						m["nextCursor"] = "page-" + page
					}
				}
				return v, drop
			}
			o, err := c.Observe(context.Background(), c.selection.Binding, completeRef())
			want := task.Unknown
			if unreadable[mode] {
				want = task.Completed
			}
			switch mode {
			case "running":
				want = task.Running
			case "failed":
				want = task.Failed
			case "interrupted":
				want = task.Interrupted
			}
			if want == task.Unknown {
				if err == nil {
					t.Fatalf("ambiguous observation accepted: %+v", o)
				}
			} else if err != nil || o.Lifecycle != want || o.Result != "" || o.Unreadable != unreadable[mode] {
				t.Fatalf("observation: %+v %v", o, err)
			}
			if mode == "unending-items" && itemPages != evidencePageCount {
				t.Fatal("item pages", itemPages)
			}
			for _, q := range f.seen("thread/items/list") {
				if string(q.params["limit"]) != strconv.Itoa(evidencePageLimit) {
					t.Fatal("items asked for", string(q.params["limit"]))
				}
			}
			if len(f.seen("thread/start")) != 0 || len(f.seen("turn/start")) != 0 {
				t.Fatal("observation dispatched work")
			}
		})
	}
}

// The lifecycle of a completed turn is read without one of its items.
func TestSourceOnlyLifecycleReadsNoItem(t *testing.T) {
	c, f := newFixture(t)
	lifecycle, err := c.Lifecycle(context.Background(), c.selection.Binding, completeRef())
	if err != nil || lifecycle != task.Completed || len(f.seen("thread/items/list")) != 0 || len(f.seen("thread/read")) != 2 {
		t.Fatal(lifecycle, err, len(f.seen("thread/items/list")), len(f.seen("thread/read")))
	}
}

// What reads a selected or a delegated turn asks for its items as ever. Only a
// handed off task, which alone has the message proof, asks few at a time. Both
// read to the same number of items.
func TestSourceOnlyAsksFewItemsOnlyForAHandedOffTurn(t *testing.T) {
	const items = maxPages * pageSize
	for name, tc := range map[string]struct {
		proven, selected bool
		limit, calls     int
	}{
		"a delegated turn":             {limit: pageSize, calls: maxPages},
		"a selected turn":              {selected: true, limit: pageSize, calls: maxPages},
		"a selected turn with a proof": {proven: true, selected: true, limit: pageSize, calls: maxPages},
		"a handed off turn":            {proven: true, limit: evidencePageLimit, calls: evidencePageCount},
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
					item := map[string]any{"id": "item-" + strconv.Itoa(served), "type": "reasoning"}
					if served == items-1 {
						item = map[string]any{"id": "final", "type": "agentMessage", "phase": "final_answer", "text": "done"}
					}
					rows = append(rows, map[string]any{"turnId": "turn-exact", "item": item})
				}
				var next any
				if served < items {
					next = "from-" + strconv.Itoa(served)
				}
				return map[string]any{"data": rows, "nextCursor": next}, false
			}
			var recheck func(context.Context) error
			if tc.selected {
				recheck = func(context.Context) error { return nil }
			}
			started := time.Now()
			seen, err := c.observe(context.Background(), c.selection.Binding, completeRef(), recheck, true)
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
			return map[string]any{"data": []any{}, "nextCursor": "final"}, false
		}
		return f.response(q)
	}
	if seen, err := c.Observe(short, c.selection.Binding, completeRef()); err != task.ErrUnknown || seen.Lifecycle.Terminal() || seen.Unreadable {
		t.Fatalf("short read settled the turn: %+v %v", seen, err)
	}
	seen, err := c.Observe(t.Context(), c.selection.Binding, completeRef())
	if err != nil || seen.Lifecycle != task.Completed || seen.Result != "source-only final" || len(f.seen("thread/items/list")) != 3 {
		t.Fatal(seen, err)
	}
}
