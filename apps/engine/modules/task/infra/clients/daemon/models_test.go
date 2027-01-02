//go:build darwin || linux

package daemon

import (
	"context"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	catalogueclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/catalogue"
	"github.com/legrch/farol/tests/support/standin"
)

func TestConnectionListsEveryModel(t *testing.T) {
	r := run(t, "")
	r.Said["model/list"] = func(params map[string]any) any {
		if params["limit"] != float64(catalogueclient.PageSize) || params["includeHidden"] != true {
			t.Error("asked for ", params)
		}
		if params["cursor"] == nil {
			return standin.Result(map[string]any{
				"data": []any{modelRow("a", map[string]any{
					"hidden":    true,
					"isDefault": false,
				})},
				"nextCursor": "2",
			})
		}
		return standin.Result(map[string]any{
			"data": []any{modelRow("b", map[string]any{
				"isDefault":                 true,
				"defaultReasoningEffort":    "medium",
				"supportedReasoningEfforts": []any{map[string]any{"reasoningEffort": "medium"}},
			})},
			"nextCursor": nil,
		})
	}
	models, err := r.attach().Models(context.Background())
	medium := "medium"
	if err != nil || !reflect.DeepEqual(models, []codex.RuntimeModel{
		{ID: "a", Model: "model-a", DisplayName: "a", Hidden: true},
		{
			ID:               "b",
			Model:            "model-b",
			DisplayName:      "b",
			Default:          true,
			SupportedEfforts: []string{"medium"},
			DefaultEffort:    &medium,
		},
	}) {
		t.Error(models, err)
	}
}

func TestConnectionRefusesAModelListThatIsNone(t *testing.T) {
	page := func(next any, rows ...any) func(map[string]any) any {
		return func(map[string]any) any {
			return standin.Result(map[string]any{
				"data":       append([]any{}, rows...),
				"nextCursor": next,
			})
		}
	}
	effort := []any{map[string]any{"reasoningEffort": "low"}}
	for name, said := range map[string]func(map[string]any) any{
		"a repeated cursor": page("again"),
		"a duplicate model": page(nil, modelRow("a", nil), modelRow("b", map[string]any{"model": "model-a"})),
		"a duplicate ID":    page(nil, modelRow("a", nil), modelRow("a", map[string]any{"model": "other"})),
		"an effort not listed": page(nil, modelRow("a", map[string]any{
			"supportedReasoningEfforts": effort,
			"defaultReasoningEffort":    "high",
		})),
		"no default effort":       page(nil, modelRow("a", map[string]any{"supportedReasoningEfforts": effort})),
		"a mark that is no truth": page(nil, modelRow("a", map[string]any{"isDefault": "true"})),
		"no end said":             func(map[string]any) any { return standin.Result(map[string]any{"data": []any{}}) },
	} {
		r := run(t, "")
		r.Said["model/list"] = said
		if got, err := r.attach().Models(context.Background()); refusal(err).Code != codex.ProxyProtocolError || got != nil {
			t.Error(name, got, err)
		}
	}
}

func modelRow(id string, more map[string]any) map[string]any {
	row := map[string]any{
		"id":                        id,
		"model":                     "model-" + id,
		"displayName":               id,
		"hidden":                    false,
		"supportedReasoningEfforts": []any{},
	}
	for key, value := range more {
		row[key] = value
	}
	return row
}
