package codex

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"reflect"
	"strings"
	"testing"

	task "github.com/legrch/farol/modules/task/domain/task"
)

// The item shapes are source-only fixtures; they qualify no installed schema.
func evidenceItem(id, kind string, fields map[string]any) any {
	item := map[string]any{"id": id, "type": kind}
	for name, value := range fields {
		item[name] = value
	}
	return map[string]any{"turnId": "turn-exact", "item": item}
}

func evidenceCommand(id, status string, exit any) any {
	return evidenceItem(id, "commandExecution", map[string]any{"status": status, "exitCode": exit, "command": "PRIVATE_COMMAND", "aggregatedOutput": "PRIVATE_OUTPUT"})
}

func unprovenGaps(more ...Gap) []Gap {
	return append([]Gap{GapChangedPaths, GapCommandLines, GapHistory}, more...)
}

// evidencePages serves one reply of thread/items/list for each page, in order.
func evidencePages(f *pipeFixture, status string, page func(int) (rows []any, cursor any)) {
	served := 0
	f.handle = func(q fixtureRequest) (any, bool) {
		v, drop := f.response(q)
		switch q.method {
		case "thread/turns/list":
			v.(map[string]any)["data"].([]any)[0].(map[string]any)["status"] = status
		case "thread/items/list":
			rows, cursor := page(served)
			served++
			return map[string]any{"data": rows, "nextCursor": cursor}, false
		}
		return v, drop
	}
}

func TestSourceOnlyEvidenceHoldsCountsExitCodesAndGapsOnly(t *testing.T) {
	change := map[string]any{"status": "completed", "changes": []any{map[string]any{"path": "PRIVATE_PATH", "diff": "PRIVATE_DIFF"}}}
	for _, test := range []struct {
		name, status string
		rows         []any
		want         Evidence
	}{
		{name: "nothing recorded", status: "completed", rows: []any{},
			want: Evidence{Lifecycle: task.Completed, Gaps: unprovenGaps()}},
		{name: "settled exit codes", status: "failed", rows: []any{
			evidenceCommand("zero", "completed", 0),
			evidenceCommand("last", "completed", 255),
			evidenceItem("change", "fileChange", change),
			evidenceItem("claim", "agentMessage", map[string]any{"text": "PRIVATE_TEXT"}),
			evidenceItem("ask", "userMessage", nil),
			evidenceItem("thought", "reasoning", nil),
		}, want: Evidence{Lifecycle: task.Failed, Commands: []Command{{HasExitCode: true}, {ExitCode: 255, HasExitCode: true}}, CommandCount: 2, FileChangeCount: 1, Gaps: unprovenGaps()}},
		{name: "unsettled work", status: "interrupted", rows: []any{
			evidenceCommand("running", "inProgress", 0),
			evidenceCommand("other-status", "PRIVATE_STATUS", 1),
			evidenceCommand("null", "completed", nil),
			evidenceItem("absent", "commandExecution", map[string]any{"status": "completed"}),
			evidenceCommand("negative", "completed", -1),
			evidenceCommand("large", "completed", 256),
			evidenceCommand("fraction", "completed", 1.5),
			evidenceCommand("text", "completed", "PRIVATE_CODE"),
			evidenceCommand("known", "completed", 3),
			evidenceItem("tool", "mcpToolCall", map[string]any{"tool": "PRIVATE_TOOL"}),
			evidenceItem("new", "PRIVATE_KIND", nil),
		}, want: Evidence{Lifecycle: task.Interrupted, Commands: []Command{{}, {}, {}, {}, {}, {}, {}, {}, {ExitCode: 3, HasExitCode: true}}, CommandCount: 9, OtherCount: 2, Gaps: unprovenGaps(GapExitCodes, GapOtherItems)}},
	} {
		t.Run(test.name, func(t *testing.T) {
			c, f := newFixture(t)
			evidencePages(f, test.status, func(int) ([]any, any) { return test.rows, nil })
			got, err := c.Evidence(context.Background(), c.selection.Binding, completeRef())
			test.want.Reference = completeRef()
			if err != nil || !reflect.DeepEqual(got, test.want) {
				t.Fatalf("evidence: %+v %v", got, err)
			}
			if strings.Contains(fmt.Sprintf("%+v", got), "PRIVATE") {
				t.Fatal("vendor content disclosed")
			}
			asked := f.seen("thread/items/list")
			if len(asked) != 1 || !equals(asked[0].params, "threadId", completeRef().ThreadID) || !equals(asked[0].params, "turnId", completeRef().TurnID) || len(f.seen("thread/read")) != 2 {
				t.Fatal("history read not exact")
			}
			if len(f.seen("thread/start"))+len(f.seen("turn/start"))+len(f.seen("turn/steer"))+len(f.seen("turn/interrupt")) != 0 {
				t.Fatal("evidence dispatched work")
			}
		})
	}
}

func TestSourceOnlyEvidenceBoundsAreTold(t *testing.T) {
	t.Run("commands across pages", func(t *testing.T) {
		c, f := newFixture(t)
		evidencePages(f, "completed", func(page int) ([]any, any) {
			rows := []any{}
			for i := range maxCommands {
				rows = append(rows, evidenceCommand(fmt.Sprintf("command-%d-%d", page, i), "completed", page))
			}
			if page == 0 {
				return rows, "second"
			}
			return rows, nil
		})
		got, err := c.Evidence(context.Background(), c.selection.Binding, completeRef())
		if err != nil || got.CommandCount != 2*maxCommands || len(got.Commands) != maxCommands || got.Commands[maxCommands-1] != (Command{HasExitCode: true}) || !reflect.DeepEqual(got.Gaps, unprovenGaps(GapTruncated)) {
			t.Fatalf("bounded commands: %d %d %v %v", got.CommandCount, len(got.Commands), got.Gaps, err)
		}
		asked := f.seen("thread/items/list")
		if len(asked) != 2 || !equals(asked[1].params, "cursor", "second") {
			t.Fatal("cursor not followed")
		}
	})
	t.Run("page limit", func(t *testing.T) {
		c, f := newFixture(t)
		evidencePages(f, "completed", func(page int) ([]any, any) {
			return []any{evidenceItem(fmt.Sprintf("change-%d", page), "fileChange", nil)}, fmt.Sprintf("page-%d", page)
		})
		got, err := c.Evidence(context.Background(), c.selection.Binding, completeRef())
		if err != nil || got.FileChangeCount != maxPages || !reflect.DeepEqual(got.Gaps, unprovenGaps(GapTruncated)) || len(f.seen("thread/items/list")) != maxPages {
			t.Fatalf("bounded pages: %+v %v", got, err)
		}
	})
}

func TestSourceOnlyEvidenceDisclosesNothingInDoubt(t *testing.T) {
	for _, mode := range []string{"running", "wrong-thread", "moved-after-items", "account-changed", "missing-turn", "no-data", "no-cursor-field", "cursor-cycle", "wrong-item-turn", "no-item", "no-id", "no-type", "duplicate-id"} {
		t.Run(mode, func(t *testing.T) {
			c, f := newFixture(t)
			reads, pages := 0, 0
			f.handle = func(q fixtureRequest) (any, bool) {
				v, drop := f.response(q)
				m := v.(map[string]any)
				switch q.method {
				case "thread/read":
					reads++
					if mode == "wrong-thread" || mode == "moved-after-items" && reads == 2 {
						m["thread"].(map[string]any)["cwd"] = "/other"
					}
				case "thread/turns/list":
					row := m["data"].([]any)[0].(map[string]any)
					switch mode {
					case "running":
						row["status"] = "inProgress"
					case "missing-turn":
						row["id"] = "other-turn"
					}
				case "thread/items/list":
					pages++
					row := evidenceCommand("command", "completed", 0).(map[string]any)
					item := row["item"].(map[string]any)
					m["data"] = []any{row}
					switch mode {
					case "no-data":
						delete(m, "data")
					case "no-cursor-field":
						delete(m, "nextCursor")
					case "cursor-cycle":
						item["id"] = fmt.Sprintf("command-%d", pages)
						m["nextCursor"] = "repeat"
					case "wrong-item-turn":
						row["turnId"] = "other-turn"
					case "no-item":
						delete(row, "item")
					case "no-id":
						delete(item, "id")
					case "no-type":
						delete(item, "type")
					case "duplicate-id":
						if pages == 1 {
							m["nextCursor"] = "second"
						}
					}
				}
				return m, drop
			}
			if mode == "account-changed" {
				f.beforeReply = func(q fixtureRequest, peer net.Conn, _ *bufio.Reader) error {
					if q.method != "thread/items/list" {
						return nil
					}
					return epochNotice(peer, c.connection, "account/updated")
				}
			}
			got, err := c.Evidence(context.Background(), c.selection.Binding, completeRef())
			want := task.ErrUnknown
			if mode == "running" {
				want = task.ErrState
			}
			if !errors.Is(err, want) || !reflect.DeepEqual(got, Evidence{}) {
				t.Fatalf("disclosed in doubt: %+v %v", got, err)
			}
		})
	}
}

func TestSourceOnlyEvidenceRefusesAnotherTargetWithoutLaunch(t *testing.T) {
	c, f := newFixture(t)
	other := c.selection.Binding
	other.Model = "other-model"
	for _, test := range []struct {
		binding task.Binding
		ref     task.Reference
	}{{other, completeRef()}, {c.selection.Binding, task.Reference{ThreadID: "thread-exact"}}, {c.selection.Binding, task.Reference{ThreadID: "thread-exact", TurnID: "turn/other"}}} {
		if got, err := c.Evidence(context.Background(), test.binding, test.ref); !errors.Is(err, task.ErrIdentity) || !reflect.DeepEqual(got, Evidence{}) {
			t.Fatalf("foreign target: %+v %v", got, err)
		}
	}
	if f.checks.Load() != 0 || f.launches.Load() != 0 {
		t.Fatal("refusal reached the host")
	}
}
