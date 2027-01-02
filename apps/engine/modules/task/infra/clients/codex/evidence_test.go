package codex

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"reflect"
	"strings"
	"testing"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/pkg/fields"
)

// The item shapes are fixtures after what CLI 0.177.4 stored for a scripted
// model; they qualify no installed schema.
func evidenceItem(id, kind string, properties map[string]any) any {
	item := map[string]any{
		"id":   id,
		"type": kind,
	}
	for name, value := range properties {
		item[name] = value
	}
	return map[string]any{
		"turnId": "turn-exact",
		"item":   item,
	}
}

func evidenceCommand(id, status string, exit any) any {
	return evidenceItem(id, "commandExecution", map[string]any{
		"status":           status,
		"exitCode":         exit,
		"command":          "PRIVATE_COMMAND",
		"aggregatedOutput": "PRIVATE_OUTPUT",
	})
}

func evidenceChange(id, status string, changes ...any) any {
	return evidenceItem(id, "fileChange", map[string]any{
		"status":  status,
		"changes": changes,
	})
}

// pathChange is one entry of a file change item. move is the new name of an
// updated file and is left out when empty.
func pathChange(action, path, move string) any {
	kind := map[string]any{"type": action}
	if action == "update" {
		kind["move_path"] = nil
		if move != "" {
			kind["move_path"] = move
		}
	}
	return map[string]any{
		"path": path,
		"kind": kind,
		"diff": "PRIVATE_DIFF",
	}
}

// inRoot is a stored path under the writer root of the fixtures.
func inRoot(name string) string { return testSelection().Binding.Writer.Path + "/" + name }

func exited(code int) task.ReportedCommand {
	return task.ReportedCommand{
		ReportedExitCode: code,
		HasExitCode:      true,
	}
}

func unprovenGaps(more ...task.EvidenceGap) []task.EvidenceGap {
	return append([]task.EvidenceGap{task.GapChangedPaths, task.GapCommandLines, task.GapHistory}, more...)
}

// newEvidenceFixture is a client qualified to ask for a turn's items in order.
func newEvidenceFixture(t *testing.T) (*Client, *pipeFixture) {
	t.Helper()
	c, f := newFixture(t)
	c.message = messageQualification(c.selection)
	return c, f
}

// paged serves rows as the host would for the limit that evidence asks with.
func paged(rows []any) func(int) ([]any, any) {
	return func(page int) ([]any, any) {
		from := page * evidencePageLimit
		if len(rows) <= from+evidencePageLimit {
			return rows[from:], nil
		}
		return rows[from : from+evidencePageLimit], fmt.Sprintf("page-%d", page+1)
	}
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
			return map[string]any{
				"data":       rows,
				"nextCursor": cursor,
			}, false
		}
		return v, drop
	}
}

func TestSourceOnlyEvidenceHoldsReportedCodesNamesAndGaps(t *testing.T) {
	for _, test := range []struct {
		name   string
		status string
		rows   []any
		want   task.TurnEvidence
	}{
		{
			name:   "nothing recorded",
			status: "completed",
			rows:   []any{},
			want: task.TurnEvidence{
				Lifecycle: task.Completed,
				Gaps:      unprovenGaps(),
			},
		},
		{
			name:   "settled work",
			status: "failed",
			rows: []any{
				evidenceCommand("zero", "completed", 0),
				evidenceCommand("false", "failed", 1),
				evidenceCommand("exit", "failed", 3),
				evidenceCommand("not-found", "failed", 127),
				evidenceCommand("killed", "failed", 137),
				evidenceCommand("last", "completed", 255),
				evidenceChange("made", "completed", pathChange("add", inRoot("added.txt"), ""), pathChange("delete", inRoot("gone.txt"), "")),
				evidenceChange("moved", "completed", pathChange("update", inRoot("added.txt"), inRoot("sub/moved.txt"))),
				evidenceChange("edited", "completed", pathChange("update", inRoot("sub/moved.txt"), "")),
				evidenceItem("claim", "agentMessage", map[string]any{"text": "PRIVATE_TEXT"}),
				evidenceItem("ask", "userMessage", nil),
				evidenceItem("thought", "reasoning", nil),
			},
			want: task.TurnEvidence{
				Lifecycle:        task.Failed,
				ReportedCommands: []task.ReportedCommand{exited(0), exited(1), exited(3), exited(127), exited(137), exited(255)},
				CommandCount:     6,
				ReportedPaths:    []string{"added.txt", "gone.txt", "sub/moved.txt"},
				FileChangeCount:  3,
				Gaps:             unprovenGaps(),
			},
		},
		{
			name:   "unsettled work",
			status: "interrupted",
			rows: []any{
				evidenceCommand("running", "inProgress", 0),
				evidenceCommand("declined", "declined", 1),
				evidenceCommand("null", "completed", nil),
				evidenceItem("absent", "commandExecution", map[string]any{"status": "failed"}),
				evidenceCommand("not-started", "failed", -1),
				evidenceCommand("large", "completed", 256),
				evidenceCommand("fraction", "completed", 1.5),
				evidenceCommand("text", "completed", "PRIVATE_CODE"),
				evidenceCommand("known", "completed", 3),
				evidenceChange("unapplied", "failed", pathChange("add", inRoot("PRIVATE_HALF"), "")),
				evidenceChange("refused", "declined", pathChange("add", inRoot("PRIVATE_REFUSED"), "")),
				evidenceChange("applying", "inProgress", pathChange("add", inRoot("PRIVATE_PENDING"), "")),
				evidenceItem("unread", "fileChange", map[string]any{
					"status":  "failed",
					"changes": "PRIVATE_SHAPE",
				}),
				evidenceItem("tool", "mcpToolCall", map[string]any{"tool": "PRIVATE_TOOL"}),
				evidenceItem("new", "PRIVATE_KIND", nil),
			},
			want: task.TurnEvidence{
				Lifecycle:             task.Interrupted,
				ReportedCommands:      []task.ReportedCommand{{}, {}, {}, {}, {}, {}, {}, {}, exited(3)},
				CommandCount:          9,
				FileChangeCount:       4,
				FailedFileChangeCount: 2,
				OtherCount:            2,
				Gaps:                  unprovenGaps(task.GapExitCodes, task.GapOtherItems),
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			c, f := newEvidenceFixture(t)
			evidencePages(f, test.status, paged(test.rows))
			got, err := c.Evidence(context.Background(), clientport.EvidenceParams{
				Binding: c.selection.Binding,
				At:      completeRef(),
			})
			test.want.Reference = completeRef()
			if err != nil || !reflect.DeepEqual(got, test.want) {
				t.Fatalf("evidence: %+v %v", got, err)
			}
			if strings.Contains(fmt.Sprintf("%+v", got), "PRIVATE") {
				t.Fatal("vendor content disclosed")
			}
			asked := f.seen("thread/items/list")
			if len(asked) != max(1, (len(test.rows)+evidencePageLimit-1)/evidencePageLimit) || len(f.seen("thread/read")) != 2 {
				t.Fatal("history read not exact")
			}
			for _, q := range asked {
				if !fields.Equals(q.params, "threadId", completeRef().ThreadID) || !fields.Equals(q.params, "turnId", completeRef().TurnID) || !fields.Equals(q.params, "sortDirection", "asc") || string(q.params["limit"]) != "10" {
					t.Fatal("history page not as asked")
				}
			}
			if len(f.seen("thread/start"))+len(f.seen("turn/start"))+len(f.seen("turn/steer"))+len(f.seen("turn/interrupt")) != 0 {
				t.Fatal("evidence dispatched work")
			}
		})
	}
}

// A read that hangs leaves its caller the time to close the client and to answer,
// and one that has too little left starts nothing.
func TestSourceOnlyEvidenceLeavesItsCallerTimeToAnswer(t *testing.T) {
	const closing = 2 * time.Second
	c, f := newEvidenceFixture(t)
	release := make(chan struct{})
	evidencePages(f, "completed", func(int) ([]any, any) { <-release; return nil, nil })
	t.Cleanup(func() { close(release) })
	ctx, cancel := context.WithTimeout(context.Background(), 2*closing)
	defer cancel()
	_, err := c.Evidence(ctx, clientport.EvidenceParams{
		Binding: c.selection.Binding,
		At:      completeRef(),
	})
	deadline, _ := ctx.Deadline()
	if left := time.Until(deadline); !errors.Is(err, domain.ErrUnknown) || ctx.Err() != nil || left < closing || len(f.seen("thread/items/list")) != 1 {
		t.Fatal("the read used what its caller answers in", left, ctx.Err(), err)
	}

	late, lf := newEvidenceFixture(t)
	evidencePages(lf, "completed", paged([]any{}))
	short, stop := context.WithTimeout(context.Background(), closing+time.Second)
	defer stop()
	if _, err := late.Evidence(short, clientport.EvidenceParams{
		Binding: late.selection.Binding,
		At:      completeRef(),
	}); !errors.Is(err, domain.ErrUnknown) || lf.launches.Load() != 0 {
		t.Fatal("a read was started without time for it", lf.launches.Load(), err)
	}
}

// Only a printable name under the writer root is given; every other path is only
// counted.
func TestSourceOnlyEvidenceNamesOnlyPrintablePathsUnderTheRoot(t *testing.T) {
	root := testSelection().Binding.Writer.Path
	longest := strings.Repeat("n", maxPathBytes)
	for name, test := range map[string]struct {
		path string
		want string
	}{
		"nested":                {path: inRoot("a/b.txt"), want: "a/b.txt"},
		"dots that are a name":  {path: inRoot("..a/...b"), want: "..a/...b"},
		"not ASCII":             {path: inRoot("каталог/файл.txt"), want: "каталог/файл.txt"},
		"longest name":          {path: inRoot(longest), want: longest},
		"too long":              {path: inRoot(longest + "n")},
		"the root itself":       {path: root},
		"above the root":        {path: "/fixture/PRIVATE"},
		"beside the root":       {path: root + "-PRIVATE/file"},
		"elsewhere":             {path: "/PRIVATE"},
		"relative":              {path: "PRIVATE"},
		"climbing":              {path: root + "/../PRIVATE"},
		"not clean":             {path: root + "/a//PRIVATE"},
		"empty":                 {path: ""},
		"new line":              {path: inRoot("PRIVATE\nname")},
		"escape":                {path: inRoot("PRIVATE\x1b[2J")},
		"C1 control":            {path: inRoot("PRIVATE\u009b")},
		"line separator":        {path: inRoot("PRIVATE\u2028")},
		"reorders what follows": {path: inRoot("PRIVATE\u202etxt")},
		"name that was lost":    {path: inRoot("PRIVATE\ufffd")},
		"nothing wide":          {path: inRoot("PRIVATE\u200b")},
		"byte order mark":       {path: inRoot("\ufeffPRIVATE")},
		"joiner":                {path: inRoot("PRIVATE\u200d")},
		"tag letter":            {path: inRoot("PRIVATE\U000e0041")},
		"filler":                {path: inRoot("PRIVATE\u3164")},
		"variation selector":    {path: inRoot("PRIVATE\ufe00")},
		"supplementary one":     {path: inRoot("PRIVATE\U000e0100")},
		"text form of an emoji": {path: inRoot("PRIVATE\ufe0e")},
		"emoji form":            {path: inRoot("\u2764\ufe0f.txt"), want: "\u2764\ufe0f.txt"},
	} {
		t.Run(name, func(t *testing.T) {
			c, f := newEvidenceFixture(t)
			rows := []any{evidenceChange("change", "completed", pathChange("add", test.path, ""))}
			evidencePages(f, "completed", paged(rows))
			got, err := c.Evidence(context.Background(), clientport.EvidenceParams{
				Binding: c.selection.Binding,
				At:      completeRef(),
			})
			paths, unnamed := []string(nil), 1
			if test.want != "" {
				paths, unnamed = []string{test.want}, 0
			}
			if err != nil || !reflect.DeepEqual(got.ReportedPaths, paths) || got.UnnamedPathCount != unnamed || !reflect.DeepEqual(got.Gaps, unprovenGaps()) {
				t.Fatalf("path: %q %d %v %v", got.ReportedPaths, got.UnnamedPathCount, got.Gaps, err)
			}
		})
	}
	t.Run("a move out of the root", func(t *testing.T) {
		c, f := newEvidenceFixture(t)
		rows := []any{evidenceChange("change", "completed", pathChange("update", inRoot("kept"), "/PRIVATE"))}
		evidencePages(f, "completed", paged(rows))
		got, err := c.Evidence(context.Background(), clientport.EvidenceParams{
			Binding: c.selection.Binding,
			At:      completeRef(),
		})
		if err != nil || !reflect.DeepEqual(got.ReportedPaths, []string{"kept"}) || got.UnnamedPathCount != 1 {
			t.Fatalf("move: %q %d %v", got.ReportedPaths, got.UnnamedPathCount, err)
		}
	})
}

// A completed change that cannot be read makes the whole answer unknown: fewer
// names would pass for fewer changes.
func TestSourceOnlyEvidenceRefusesAChangeItCannotRead(t *testing.T) {
	good := func(edit func(map[string]any)) any {
		change := pathChange("update", inRoot("file"), inRoot("moved")).(map[string]any)
		edit(change)
		return []any{change}
	}
	for name, changes := range map[string]any{
		"no list":             nil,
		"not a list":          "PRIVATE",
		"entry not an object": []any{"PRIVATE"},
		"no path":             good(func(c map[string]any) { delete(c, "path") }),
		"path not a string":   good(func(c map[string]any) { c["path"] = 7 }),
		"no kind":             good(func(c map[string]any) { delete(c, "kind") }),
		"unknown kind":        good(func(c map[string]any) { c["kind"] = map[string]any{"type": "PRIVATE"} }),
		"move not a string": good(func(c map[string]any) {
			c["kind"] = map[string]any{
				"type":      "update",
				"move_path": 7,
			}
		}),
	} {
		t.Run(name, func(t *testing.T) {
			c, f := newEvidenceFixture(t)
			rows := []any{evidenceItem("change", "fileChange", map[string]any{
				"status":  "completed",
				"changes": changes,
			})}
			evidencePages(f, "completed", paged(rows))
			got, err := c.Evidence(context.Background(), clientport.EvidenceParams{
				Binding: c.selection.Binding,
				At:      completeRef(),
			})
			if !errors.Is(err, domain.ErrUnknown) || !reflect.DeepEqual(got, task.TurnEvidence{}) {
				t.Fatalf("disclosed in doubt: %+v %v", got, err)
			}
		})
	}
}

// The status says whether an item counts as done, so one that is missing or new
// cannot be read.
func TestSourceOnlyEvidenceRefusesAStatusItCannotRead(t *testing.T) {
	for _, kind := range []string{"commandExecution", "fileChange"} {
		for name, properties := range map[string]map[string]any{
			"no status":      {},
			"null":           {"status": nil},
			"not a string":   {"status": 7},
			"empty":          {"status": ""},
			"another status": {"status": "PRIVATE"},
		} {
			t.Run(kind+" "+name, func(t *testing.T) {
				c, f := newEvidenceFixture(t)
				properties["exitCode"], properties["changes"] = 0, []any{}
				evidencePages(f, "completed", paged([]any{evidenceItem("item", kind, properties)}))
				got, err := c.Evidence(context.Background(), clientport.EvidenceParams{
					Binding: c.selection.Binding,
					At:      completeRef(),
				})
				if !errors.Is(err, domain.ErrUnknown) || !reflect.DeepEqual(got, task.TurnEvidence{}) {
					t.Fatalf("disclosed in doubt: %+v %v", got, err)
				}
			})
		}
	}
}

// Without the message witness the order of the items is not qualified, so
// nothing is read.
func TestSourceOnlyEvidenceNeedsTheMessageWitness(t *testing.T) {
	c, f := newFixture(t)
	got, err := c.Evidence(context.Background(), clientport.EvidenceParams{
		Binding: c.selection.Binding,
		At:      completeRef(),
	})
	if !errors.Is(err, domain.ErrUnknown) || !reflect.DeepEqual(got, task.TurnEvidence{}) || len(f.requests) != 0 {
		t.Fatalf("unqualified read: %+v %v %d", got, err, len(f.requests))
	}
}

// Paging ends while there is time left to check what was read, and the turn is
// told as truncated.
func TestSourceOnlyEvidenceStopsPagingInTimeToAnswer(t *testing.T) {
	for _, test := range []struct {
		spentAfter int
		pages      int
	}{{0, 1}, {3, 3}} {
		served := 0
		read := func(context.Context, string, any) (map[string]json.RawMessage, error) {
			served++
			return fields.Parse([]byte(fmt.Sprintf(`{"data":[{"turnId":"turn-exact","item":{"id":"reason-%d","type":"reasoning"}}],"nextCursor":"page-%d"}`, served, served)))
		}
		got, err := readEvidence(context.Background(), read, completeRef(), testSelection().Binding.Writer.Path, func() bool { return served >= test.spentAfter })
		if err != nil || served != test.pages || !reflect.DeepEqual(got.Gaps, unprovenGaps(task.GapTruncated)) {
			t.Fatalf("paging: %d %v %v", served, got.Gaps, err)
		}
	}
}

func TestSourceOnlyEvidenceBoundsAreTold(t *testing.T) {
	t.Run("commands across pages", func(t *testing.T) {
		c, f := newEvidenceFixture(t)
		rows := []any{}
		for i := range maxCommands + evidencePageLimit {
			rows = append(rows, evidenceCommand(fmt.Sprintf("command-%d", i), "completed", i/evidencePageLimit))
		}
		evidencePages(f, "completed", paged(rows))
		got, err := c.Evidence(context.Background(), clientport.EvidenceParams{
			Binding: c.selection.Binding,
			At:      completeRef(),
		})
		if err != nil || got.CommandCount != len(rows) || len(got.ReportedCommands) != maxCommands || got.ReportedCommands[maxCommands-1] != exited((maxCommands-1)/evidencePageLimit) || !reflect.DeepEqual(got.Gaps, unprovenGaps(task.GapTruncated)) {
			t.Fatalf("bounded commands: %d %d %v %v", got.CommandCount, len(got.ReportedCommands), got.Gaps, err)
		}
		asked := f.seen("thread/items/list")
		if len(asked) != 8 || !fields.Equals(asked[1].params, "cursor", "page-1") {
			t.Fatal("cursor not followed")
		}
	})
	t.Run("names", func(t *testing.T) {
		c, f := newEvidenceFixture(t)
		evidencePages(f, "completed", func(int) ([]any, any) {
			changes := []any{}
			for i := range maxPaths + 2 {
				changes = append(changes, pathChange("add", inRoot(fmt.Sprintf("file-%d", i)), ""))
			}
			// A name already given is not left out a second time.
			changes = append(changes, pathChange("delete", inRoot("file-0"), ""))
			return []any{evidenceChange("change", "completed", changes...)}, nil
		})
		got, err := c.Evidence(context.Background(), clientport.EvidenceParams{
			Binding: c.selection.Binding,
			At:      completeRef(),
		})
		if err != nil || len(got.ReportedPaths) != maxPaths || got.ReportedPaths[maxPaths-1] != fmt.Sprintf("file-%d", maxPaths-1) || got.UnnamedPathCount != 2 || !reflect.DeepEqual(got.Gaps, unprovenGaps(task.GapTruncated)) {
			t.Fatalf("bounded names: %d %d %v %v", len(got.ReportedPaths), got.UnnamedPathCount, got.Gaps, err)
		}
	})
	t.Run("page limit", func(t *testing.T) {
		c, f := newEvidenceFixture(t)
		evidencePages(f, "completed", func(page int) ([]any, any) {
			return []any{evidenceChange(fmt.Sprintf("change-%d", page), "failed")}, fmt.Sprintf("page-%d", page)
		})
		got, err := c.Evidence(context.Background(), clientport.EvidenceParams{
			Binding: c.selection.Binding,
			At:      completeRef(),
		})
		if err != nil || got.FileChangeCount != evidencePageCount || !reflect.DeepEqual(got.Gaps, unprovenGaps(task.GapTruncated)) || len(f.seen("thread/items/list")) != evidencePageCount {
			t.Fatalf("bounded pages: %+v %v", got, err)
		}
	})
}

func TestSourceOnlyEvidenceDisclosesNothingInDoubt(t *testing.T) {
	for _, mode := range []string{"running", "wrong-thread", "moved-after-items", "account-changed", "missing-turn", "no-data", "no-cursor-field", "cursor-cycle", "wrong-item-turn", "no-item", "no-id", "no-type", "duplicate-id"} {
		t.Run(mode, func(t *testing.T) {
			c, f := newEvidenceFixture(t)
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
			got, err := c.Evidence(context.Background(), clientport.EvidenceParams{
				Binding: c.selection.Binding,
				At:      completeRef(),
			})
			want := domain.ErrUnknown
			if mode == "running" {
				want = domain.ErrState
			}
			if !errors.Is(err, want) || !reflect.DeepEqual(got, task.TurnEvidence{}) {
				t.Fatalf("disclosed in doubt: %+v %v", got, err)
			}
		})
	}
}

func TestSourceOnlyEvidenceRefusesAnotherTargetWithoutLaunch(t *testing.T) {
	c, f := newEvidenceFixture(t)
	other := c.selection.Binding
	other.Model = "other-model"
	for _, test := range []struct {
		binding task.Binding
		ref     task.Reference
	}{{other, completeRef()}, {c.selection.Binding, task.Reference{ThreadID: "thread-exact"}}, {c.selection.Binding, task.Reference{
		ThreadID: "thread-exact",
		TurnID:   "turn/other",
	}}} {
		if got, err := c.Evidence(context.Background(), clientport.EvidenceParams{
			Binding: test.binding,
			At:      test.ref,
		}); !errors.Is(err, domain.ErrIdentity) || !reflect.DeepEqual(got, task.TurnEvidence{}) {
			t.Fatalf("foreign target: %+v %v", got, err)
		}
	}
	if f.checks.Load() != 0 || f.launches.Load() != 0 {
		t.Fatal("refusal reached the host")
	}
}
