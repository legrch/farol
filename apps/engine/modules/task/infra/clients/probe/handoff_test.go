package probe

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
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
		extra string
		taken string
		want  bool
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

// listing is the compatible schema with the items list of Codex 0.180.0, cut
// from what it generates.
func listing(t *testing.T) generated {
	t.Helper()
	raw, err := os.ReadFile("testdata/items-0.180.0.json")
	if err != nil {
		t.Fatal(err)
	}
	var cut struct {
		List map[string]any `json:"v2/ThreadItemsListResponse.json"`
	}
	if err := json.Unmarshal(raw, &cut); err != nil {
		t.Fatal(err)
	}
	g := compatible(t)
	g["v2/ThreadItemsListResponse.json"] = cut.List
	return g
}

func listed(g generated) []any {
	return list(child(g["v2/ThreadItemsListResponse.json"], "definitions", "ThreadListItem", "anyOf"))
}

func TestItemsListOfNamedEntriesIsProven(t *testing.T) {
	read := listing(t).source()
	for name, proof := range map[string]codex.Witness{
		"handoff": witness(read.handoff(output)),
		"message": witness(read.control(output, message)),
	} {
		if !proof.Supported() {
			t.Error(name, proof)
		}
	}
}

func TestItemsListRefusesARowThatCouldBeSomethingElse(t *testing.T) {
	// flat gives the variants beside ThreadItem one more.
	flat := func(g generated, variant string) {
		member := record(listed(g)[1])
		member["oneOf"] = append(list(member["oneOf"]), value(t, variant))
	}
	answer := func(properties, required string) func(generated) {
		return func(g generated) {
			flat(g, fmt.Sprintf(`{"type":"object","properties":{"id":{"type":"string"},"type":{"enum":["agentMessage"],"type":"string"}%s},"required":["id","type"%s]}`, properties, required))
		}
	}
	const text = `,"text":{"type":"string"}`
	const phase = `,"phase":{"anyOf":[{"$ref":"#/definitions/MessagePhase"},{"type":"null"}]}`
	whole := listing(t)
	answer(text+phase, `,"text"`)(whole)
	if !witness(whole.source().handoff(output)).Supported() {
		t.Fatal("a whole answer beside ThreadItem was refused")
	}
	for name, change := range map[string]func(generated){
		"an answer with no phase":      answer(text, `,"text"`),
		"an answer with no text":       answer(phase, ``),
		"an answer with optional text": answer(text+phase, ``),
		"a message with no ID": func(g generated) {
			flat(g, `{"type":"object","properties":{"type":{"enum":["userMessage"],"type":"string"}},"required":["type"]}`)
		},
		"a variant of any type":         func(g generated) { flat(g, `{"type":"object","properties":{"id":{"type":"string"}}}`) },
		"a variant that is a reference": func(g generated) { flat(g, `{"$ref":"#/definitions/Other"}`) },
		"a third member that is a reference": func(g generated) {
			union := record(child(g["v2/ThreadItemsListResponse.json"], "definitions", "ThreadListItem"))
			union["anyOf"] = append(listed(g), value(t, `{"$ref":"#/definitions/Other"}`))
		},
		"no ThreadItem": func(g generated) {
			union := record(child(g["v2/ThreadItemsListResponse.json"], "definitions", "ThreadListItem"))
			union["anyOf"] = listed(g)[1:]
		},
		"a row with no turn": func(g generated) {
			record(child(g["v2/ThreadItemsListResponse.json"], "definitions", "ThreadListEntry"))["required"] = []any{"item"}
		},
		"a turn that is no property": func(g generated) {
			drop(t, g["v2/ThreadItemsListResponse.json"], "definitions", "ThreadListEntry", "properties", "turnId")
		},
		"rows that name nothing": func(g generated) {
			record(child(g["v2/ThreadItemsListResponse.json"], "properties", "data"))["items"] = map[string]any{"$ref": "Entry.json"}
		},
	} {
		g := listing(t)
		change(g)
		lacks(t, g, name)
	}
}

func TestMessageProofAsksEveryUserMessageForItsClientID(t *testing.T) {
	for _, place := range []string{"beside", "within"} {
		g := listing(t)
		variants := list(child(listed(g)[1], "oneOf"))
		if place == "within" {
			variants = list(child(g["v2/ThreadItemsListResponse.json"], "definitions", "ThreadItem", "oneOf"))
		}
		drop(t, variants[0], "properties", "clientId")
		read := g.source()
		if !witness(read.handoff(output)).Supported() {
			t.Error(place, " the handoff does not ask for a client ID")
		}
		if got := witness(read.control(output, message)); got != (codex.Witness{Code: codex.MessageLacking}) {
			t.Error(place, got)
		}
	}
}

// The variants of ThreadItem itself are held to what those beside it are.
func TestItemsListRefusesAThreadItemThatCouldBeSomethingElse(t *testing.T) {
	const typed = `"type":{"enum":["later"],"type":"string"}`
	own := func(g generated, variant string) {
		definition := record(child(g["v2/ThreadItemsListResponse.json"], "definitions", "ThreadItem"))
		definition["oneOf"] = append(list(definition["oneOf"]), value(t, variant))
	}
	narrowed := listing(t)
	own(narrowed, `{"type":"object","properties":{`+typed+`},"required":["type"],"anyOf":[{"type":"object","required":["fileId"],"properties":{"fileId":{"type":"string"}}}]}`)
	if !witness(narrowed.source().handoff(output)).Supported() {
		t.Error("an item that asks for more of itself was refused")
	}
	for name, variant := range map[string]string{
		"no object":                 `{"properties":{` + typed + `},"required":["type"]}`,
		"a variant of any type":     `{"type":"object","properties":{},"required":["type"]}`,
		"a type that may be absent": `{"type":"object","properties":{` + typed + `}}`,
		"a reference":               `{"type":"object","properties":{` + typed + `},"required":["type"],"$ref":"#/definitions/Other"}`,
		"all of another":            `{"type":"object","properties":{` + typed + `},"required":["type"],"allOf":[{"$ref":"#/definitions/Other"}]}`,
		"one of several":            `{"type":"object","properties":{` + typed + `},"required":["type"],"oneOf":[{"type":"object"}]}`,
		"any of another type":       `{"type":"object","properties":{` + typed + `},"required":["type"],"anyOf":[{"type":"object","properties":{"type":{"type":"string"}}}]}`,
		"any of a reference":        `{"type":"object","properties":{` + typed + `},"required":["type"],"anyOf":[{"$ref":"#/definitions/Other"}]}`,
	} {
		g := listing(t)
		own(g, variant)
		lacks(t, g, name)
	}
}

// One variant proves the workspace-write sandbox, so no other may name it.
func TestASandboxNamedTwiceIsNotProven(t *testing.T) {
	// twice names the mode in a second variant, in every file that has the policy:
	// the copies of one definition have to agree.
	twice := func(change func(first, second map[string]any)) generated {
		g := unattendable(t)
		for _, schema := range g {
			policy := record(child(schema, "definitions", "SandboxPolicy"))
			for _, variant := range list(child(schema, "definitions", "SandboxPolicy", "oneOf")) {
				if includes(child(variant, "properties", "type", "enum"), "workspaceWrite") {
					second := maps.Clone(record(variant))
					second["properties"] = maps.Clone(record(second["properties"]))
					change(record(child(variant, "properties")), record(second["properties"]))
					policy["oneOf"] = append(list(policy["oneOf"]), second)
				}
			}
		}
		return g
	}
	lacks(t, twice(func(_, second map[string]any) { delete(second, "writableRoots") }), "two sandboxes of one name")
	// Closed temporary directories of another variant say nothing of this one.
	g := twice(func(first, _ map[string]any) { delete(first, "excludeSlashTmp") })
	if closes(child(g["ClientRequest.json"], "definitions", "SandboxPolicy")) {
		t.Error("closed by another variant than the one that is proven")
	}
}
