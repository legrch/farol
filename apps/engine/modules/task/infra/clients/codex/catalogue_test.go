//go:build darwin || linux

package codex

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	catalogueclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/catalogue"
	daemonclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/daemon"
	"github.com/legrch/farol/pkg/fields"
	"github.com/legrch/farol/tests/support/standin"
)

func TestTurnLifecycleMapsOnlyKnownStatuses(t *testing.T) {
	for raw, want := range map[string]task.Lifecycle{
		`{"status":"inProgress"}`:  task.Running,
		`{"status":"completed"}`:   task.Completed,
		`{"status":"failed"}`:      task.Failed,
		`{"status":"interrupted"}`: task.Interrupted,
	} {
		m, err := fields.Parse([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		if got, ok := turnLifecycle(m); !ok || got != want {
			t.Fatalf("%s: %v %v", raw, got, ok)
		}
	}
	for _, raw := range []string{`{}`, `{"status":null}`, `{"status":"paused"}`, `{"status":3}`} {
		m, err := fields.Parse([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		if got, ok := turnLifecycle(m); ok || got != task.Unknown {
			t.Fatalf("%s accepted: %v", raw, got)
		}
	}
}

// TestStandInProxy is the entry point invoked by the fixture executable.
func TestStandInProxy(t *testing.T) { standin.Proxy(t) }

// The approval of a route and the client that works over it accept the same
// pages of project/list, or a route could be approved that never works.
func TestBothReadersOfTheCatalogueJudgePagesAlike(t *testing.T) {
	bound := testSelection().Binding
	rooted := func(path any) map[string]any { return map[string]any{"path": path} }
	project := func(id string, roots ...any) map[string]any {
		return map[string]any{
			"id":    id,
			"roots": append([]any{}, roots...),
		}
	}
	saved := project(bound.ProjectID, rooted(bound.Project.Path))
	page := func(next any, rows ...any) map[string]any {
		return map[string]any{
			"data":       rows,
			"nextCursor": next,
		}
	}
	beside := func(row any) []map[string]any { return []map[string]any{page(nil, saved, row)} }
	many := func(n int) (rows []any) {
		for at := range n {
			rows = append(rows, project(fmt.Sprint("p", at)))
		}
		return rows
	}
	roots := func(n int) (listed []any) {
		for at := range n {
			listed = append(listed, rooted(fmt.Sprint("/r/", at)))
		}
		return listed
	}
	for name, row := range map[string]struct {
		pages []map[string]any
		good  bool
	}{
		"one page":            {beside(project("two", rooted("/a"))), true},
		"no roots of one":     {beside(project("two")), true},
		"the most roots":      {beside(project("two", roots(100)...)), true},
		"the most rows":       {[]map[string]any{page(nil, append(many(catalogueclient.PageSize-1), saved)...)}, true},
		"two pages":           {[]map[string]any{page("2", saved), page(nil, project("two"))}, true},
		"no end said":         {[]map[string]any{{"data": []any{saved}}}, false},
		"no rows":             {[]map[string]any{{"nextCursor": nil}}, false},
		"too many rows":       {[]map[string]any{page(nil, append(many(catalogueclient.PageSize), saved)...)}, false},
		"an empty cursor":     {[]map[string]any{page("", saved)}, false},
		"a cursor of numbers": {[]map[string]any{page(2, saved)}, false},
		"a row that is none":  {beside("two"), false},
		"an odd ID":           {beside(project("a b")), false},
		"an ID twice":         {beside(project(bound.ProjectID)), false},
		"an ID on two pages":  {[]map[string]any{page("2", saved), page(nil, project(bound.ProjectID))}, false},
		"roots left out":      {beside(map[string]any{"id": "two"}), false},
		"too many roots":      {beside(project("two", roots(101)...)), false},
		"a root that is text": {beside(project("two", "/a")), false},
		"a root without path": {beside(project("two", map[string]any{})), false},
		"a relative root":     {beside(project("two", rooted("a"))), false},
		"an unclean root":     {beside(project("two", rooted("/a/../b"))), false},
	} {
		t.Run(name, func(t *testing.T) {
			answer := func(cursor any) map[string]any {
				if cursor == "2" {
					return row.pages[1]
				}
				return row.pages[0]
			}
			c, f := newFixture(t)
			f.handle = func(q fixtureRequest) (any, bool) {
				if q.method == "project/list" {
					var cursor string
					if _, named := q.params["cursor"]; named {
						cursor, _ = fields.Text(q.params, "cursor")
					}
					return answer(cursor), false
				}
				return f.response(q)
			}
			_, worked := c.Supports(context.Background(), c.selection.Binding)
			r := standin.New(t)
			connections := daemonclient.NewConnections(filepath.Join(r.Root, "scratch"))
			r.Start("")
			r.Said["project/list"] = func(params map[string]any) any { return standin.Result(answer(params["cursor"])) }
			attached, err := connections.Attach(context.Background(), r.Host)
			if err != nil {
				t.Fatal("attach: ", err)
			}
			t.Cleanup(func() { _ = attached.Close() })
			_, approved := attached.Projects(context.Background())
			if (worked == nil) != row.good || (approved == nil) != row.good {
				t.Errorf("the client %v, the approval %v", worked, approved)
			}
		})
	}
}
