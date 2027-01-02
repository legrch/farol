//go:build darwin || linux

package codex

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

func TestProjectsRefuseAListThatIsNone(t *testing.T) {
	row := map[string]any{
		"id":    "one",
		"roots": []any{},
	}
	pages := func(next any, rows ...any) func(map[string]any) any {
		return func(map[string]any) any {
			return result(map[string]any{
				"data":       rows,
				"nextCursor": next,
			})
		}
	}
	for name, page := range map[string]func(map[string]any) any{
		"no rows":   func(map[string]any) any { return result(map[string]any{}) },
		"no object": func(map[string]any) any { return result("projects") },
		"an odd project": pages(nil, map[string]any{
			"id":    "a b",
			"roots": []any{},
		}),
		"no roots":      pages(nil, map[string]any{"id": "one"}),
		"no project":    pages(nil, "one"),
		"the same page": pages("again", row),
		"an empty page": pages("", row),
		"a number":      pages(2, row),
		"without an end": func(params map[string]any) any {
			from, _ := params["cursor"].(string)
			return result(map[string]any{
				"data": []any{map[string]any{
					"id":    "p" + from,
					"roots": []any{},
				}},
				"nextCursor": from + "x",
			})
		},
	} {
		r := run(t, "")
		r.said["project/list"] = page
		if got, err := r.attach().Projects(context.Background()); refusal(err) != *codex.RefuseRoute(codex.ProjectCatalogue) || got != nil {
			t.Error(name, got, err)
		}
	}
	r := run(t, "")
	r.said["project/list"] = func(map[string]any) any { return []map[string]any{{"error": map[string]any{"code": 1}}} }
	if _, err := r.attach().Projects(context.Background()); refusal(err).Code != codex.ProxyRPCError {
		t.Error("refused: ", err)
	}
}
