package probe

import (
	"fmt"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

// both applies one change to a file and to its copy in the client schema, so that
// a refusal is for the change and not for a difference between the two.
func both(g generated, name, definition string, change func(any)) {
	change(schemas(g).of(name, definition))
	if embedded := child(g["ClientRequest.json"], "definitions", name); definition == "" && present(embedded) {
		change(embedded)
	}
}

func lacks(t *testing.T, g generated, what string) {
	t.Helper()
	if got := witness(g.source().handoff(output)); got != (codex.Witness{Code: codex.HandoffLacking}) {
		t.Error(what, " answered ", got)
	}
}

func TestHandoffAsksForEveryFieldAndMethod(t *testing.T) {
	for _, field := range handoffFields {
		g := compatible(t)
		both(g, field[0], field[1], func(schema any) { drop(t, schema, "properties", field[2]) })
		lacks(t, g, fmt.Sprint(field))
	}
	for _, object := range handoffRequired {
		for _, name := range object.names {
			g := compatible(t)
			both(g, object.file, object.definition, func(schema any) {
				names := list(child(schema, "required"))
				if !slices.Contains(names, any(name)) {
					t.Fatal("the fixture does not require ", object.file, name)
				}
				record(schema)["required"] = slices.DeleteFunc(slices.Clone(names), func(one any) bool { return one == any(name) })
			})
			lacks(t, g, fmt.Sprint(object.file, " ", object.definition, " ", name))
		}
	}
	for _, method := range handoffMethods {
		g := compatible(t)
		g["ClientRequest.json"]["oneOf"] = slices.DeleteFunc(list(g["ClientRequest.json"]["oneOf"]), func(candidate any) bool {
			return includes(child(candidate, "properties", "method", "enum"), method[0])
		})
		lacks(t, g, method[0])
	}
}

func TestHandoffAsksForTheValuesItSends(t *testing.T) {
	for name, change := range map[string]func(generated){
		"turn status":   func(g generated) { drop(t, g["v2/ThreadTurnsListResponse.json"], "definitions", "TurnStatus") },
		"message phase": func(g generated) { drop(t, g["v2/ThreadItemsListResponse.json"], "definitions", "MessagePhase") },
		"items":         func(g generated) { drop(t, g["v2/ThreadItemsListResponse.json"], "definitions", "ThreadItem") },
		"sandbox":       func(g generated) { drop(t, g["v2/ThreadStartResponse.json"], "definitions", "SandboxPolicy") },
		"a path":        func(g generated) { drop(t, g["v2/ProjectListResponse.json"], "definitions", "AbsolutePathBuf") },
	} {
		g := compatible(t)
		change(g)
		lacks(t, g, name)
	}
}

func TestItemsCursorAdmitsAnchorsBesideTexts(t *testing.T) {
	const anchored = `{"properties":{"cursor":{"anyOf":[{"$ref":"#/definitions/ThreadItemsListCursor"},{"type":"null"}%s]}},"definitions":{"ThreadItemsListCursor":{"anyOf":[%s]}}}`
	for _, tc := range []struct {
		extra, taken string
		want         bool
	}{{"", `{"type":"string"},{"type":"object"}`, true}, {"", `{"type":"string","maxLength":4}`, false}, {"", `{"type":"object"}`, false}, {`,{"type":"integer"}`, `{"type":"string"}`, false}} {
		if itemsCursor(value(t, fmt.Sprintf(anchored, tc.extra, tc.taken))) != tc.want {
			t.Error(tc)
		}
	}
	if !itemsCursor(value(t, `{"properties":{"cursor":{"type":["string","null"]}}}`)) {
		t.Error("a plain cursor was refused")
	}
}

func TestTurnRowsAreProvenByTheirReference(t *testing.T) {
	const rows = `{"properties":{"data":{"type":"array","items":{"$ref":"#/definitions/%[1]s"}}},"definitions":{"%[1]s":{"type":"object","required":["id","status"],"properties":{"id":{"type":"string"},"status":{"$ref":"#/definitions/%[2]s"}}}}}`
	if !turnRows(value(t, fmt.Sprintf(rows, "ThreadTurn", "TurnStatus"))) || turnRows(value(t, fmt.Sprintf(rows, "Turn", "Other"))) || turnRows(value(t, `{}`)) {
		t.Error("turn rows")
	}
}

func TestHandoffRefusesUnusableShapes(t *testing.T) {
	shared := func(name string, value any) func(generated) {
		return func(g generated) { record(child(g["ClientRequest.json"], "definitions"))[name] = value }
	}
	for name, change := range map[string]func(generated){
		"no user input":       shared("UserInput", map[string]any{}),
		"a sandbox of a text": shared("SandboxPolicy", map[string]any{"type": "string"}),
		"a text sandbox variant": func(g generated) {
			for _, variant := range list(child(g["ClientRequest.json"], "definitions", "SandboxPolicy", "oneOf")) {
				record(variant)["type"] = "string"
			}
		},
		"a turn status that is none": func(g generated) {
			record(child(g["v2/ThreadTurnsListResponse.json"], "definitions"))["TurnStatus"] = false
		},
		"a read that is no object": func(g generated) { g["v2/ThreadReadResponse.json"]["type"] = "string" },
		"a next cursor of another": func(g generated) {
			record(child(g["v2/ThreadItemsListResponse.json"], "properties"))["nextCursor"] = map[string]any{"$ref": "#/definitions/ThreadItemsListCursor"}
		},
		"a project binding of another": func(g generated) {
			both(g, "ThreadStartParams", "", func(schema any) {
				record(child(schema, "properties"))["projectId"] = map[string]any{"type": "boolean"}
			})
		},
		"rows that name nothing": func(g generated) {
			record(child(g["v2/ThreadTurnsListResponse.json"], "properties", "data"))["items"] = map[string]any{"$ref": "Turn.json"}
		},
	} {
		g := compatible(t)
		change(g)
		lacks(t, g, name)
	}
}
