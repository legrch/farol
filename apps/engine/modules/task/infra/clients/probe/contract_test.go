package probe

import (
	"encoding/json"
	"errors"
	"os"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

const output = "codex-cli 0.153.4\n"

// These digests pin the reduced fixture, including the resume shapes from
// 0.180.0. Adding a method to ClientRequest changes the baseline of every proof.
var desktop = codex.Probed{
	Version: "0.153.4", Protocol: codex.Protocol, SchemaSHA256: "cc6e66c307e8b81c054cb5401938ac734d336d82aa6b5067a281d7f8efa07dbb",
	Handoff:   codex.Witness{BaseSchemaSHA256: "cc6e66c307e8b81c054cb5401938ac734d336d82aa6b5067a281d7f8efa07dbb", SchemaSHA256: "bf2e88186ab602f6ff807c6ece0c9c5c9c6a4196572d14eae3ccfb6e74e5d354"},
	Followup:  codex.Witness{BaseSchemaSHA256: "bf2e88186ab602f6ff807c6ece0c9c5c9c6a4196572d14eae3ccfb6e74e5d354", SchemaSHA256: "5124b45c480376d44fad22f4ef886211a8dd3b8752b5c88ea49dab3bf3c9a27b"},
	Message:   codex.Witness{BaseSchemaSHA256: "bf2e88186ab602f6ff807c6ece0c9c5c9c6a4196572d14eae3ccfb6e74e5d354", SchemaSHA256: "6239a58bb6324f5d3e0832bbc45afe4b54173bd183bdbb274ed69ca2e7a8ba4b"},
	Interrupt: codex.Witness{BaseSchemaSHA256: "bf2e88186ab602f6ff807c6ece0c9c5c9c6a4196572d14eae3ccfb6e74e5d354", SchemaSHA256: "77e2558c5e934aa2d5426924327a1635dcd3f924f09e3f87670fdd6d417f851f"},
	// The recorded schema knows no unattended turn.
	Unattended: codex.Witness{Code: codex.HandoffLacking},
}

// generated is a schema in memory: every file of testdata/schema.json, which
// holds only the parts that Farol reads.
type generated map[string]map[string]any

func compatible(t *testing.T) generated {
	t.Helper()
	raw, err := os.ReadFile("testdata/schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var files generated
	if err := json.Unmarshal(raw, &files); err != nil {
		t.Fatal(err)
	}
	return files
}

func (g generated) source() source {
	return func(name string) (file, error) {
		value, present := g[name]
		if !present {
			return file{}, refuse(codex.SchemaUnsafe)
		}
		raw, err := json.Marshal(value)
		return file{bytes: raw, value: value}, err
	}
}

// drop removes one member; it must have been there.
func drop(t *testing.T, value any, keys ...string) {
	t.Helper()
	parent, last := record(child(value, keys[:len(keys)-1]...)), keys[len(keys)-1]
	if _, present := parent[last]; !present {
		t.Fatal("the fixture has no ", keys)
	}
	delete(parent, last)
}

func code(err error) string {
	var failed *domain.CodexFailure
	if err == nil || !errors.As(err, &failed) {
		return ""
	}
	return failed.Code
}

func TestProofsAreThoseOfTheDesktop(t *testing.T) {
	read := compatible(t).source()
	base, _, err := read.base(output)
	if err != nil || base != desktop.SchemaSHA256 {
		t.Error("base ", base, err)
	}
	if got := witness(read.handoff(output)); got != desktop.Handoff {
		t.Error("handoff ", got)
	}
	for name, tc := range map[string]struct {
		control control
		want    codex.Witness
	}{"followup": {followup, desktop.Followup}, "message": {message, desktop.Message}, "interrupt": {interrupt, desktop.Interrupt}} {
		if got := witness(read.control(output, tc.control)); got != tc.want {
			t.Error(name, got)
		}
	}
}

func TestVersionIsOnlyWhatCodexPrints(t *testing.T) {
	for said, want := range map[string]string{"codex-cli 0.153.4\n": "0.153.4", "codex-cli 1.2.3-alpha.1": "1.2.3-alpha.1",
		"codex 0.153.4": "", "codex-cli 0.153": "", "codex-cli 0.153.4 extra": "", "\ncodex-cli 0.153.4": "", "": ""} {
		if got := versionOf(said); got != want {
			t.Errorf("%q: %q", said, got)
		}
	}
}

func TestBaselineRefusesWhatFarolCannotDoWithout(t *testing.T) {
	for want, change := range map[string]func(generated){
		codex.DynamicToolsLacking: func(g generated) { drop(t, g["v2/ThreadStartParams.json"], "properties", "dynamicTools") },
		codex.CorrelationLacking:  func(g generated) { drop(t, g["DynamicToolCallParams.json"], "required") },
		codex.DescendantsLacking: func(g generated) {
			drop(t, g["v2/ThreadListParams.json"], "properties", "ancestorThreadId")
		},
		codex.AgentsLacking: func(g generated) {
			drop(t, g["v2/ThreadReadResponse.json"], "definitions", "ThreadItem")
		},
		codex.CompactionLacking: func(g generated) { drop(t, g["ClientRequest.json"], "oneOf") },
		codex.SchemaUnsafe:      func(g generated) { delete(g, "ServerRequest.json") },
	} {
		g := compatible(t)
		change(g)
		if _, _, err := g.source().base(output); code(err) != want {
			t.Error(want, " answered ", err)
		}
	}
	if _, _, err := compatible(t).source().base("codex 1"); code(err) != codex.VersionInvalid {
		t.Error("version: ", err)
	}
	g := compatible(t)
	g["ServerRequest.json"]["oneOf"] = []any{}
	if _, _, err := g.source().base(output); code(err) != codex.CorrelationLacking {
		t.Error("server request: ", err)
	}
}

func TestControlsNameWhatIsLacking(t *testing.T) {
	for name, tc := range map[string]struct {
		control control
		want    string
		change  func(generated)
	}{
		"no latest first": {followup, codex.FollowupLacking, func(g generated) {
			for _, turns := range []any{g["v2/ThreadTurnsListParams.json"], child(g["ClientRequest.json"], "definitions", "ThreadTurnsListParams")} {
				drop(t, turns, "properties", "sortDirection")
			}
		}},
		"no client message ID": {message, codex.MessageLacking, func(g generated) {
			for _, start := range []any{g["v2/TurnStartParams.json"], child(g["ClientRequest.json"], "definitions", "TurnStartParams")} {
				drop(t, start, "properties", "clientUserMessageId")
			}
		}},
		"interrupt takes more":   {interrupt, codex.InterruptLacking, func(g generated) { delete(g["v2/TurnInterruptParams.json"], "required") }},
		"interrupt is not there": {interrupt, codex.SchemaUnsafe, func(g generated) { delete(g, "v2/TurnInterruptParams.json") }},
		"handoff is not there":   {message, codex.HandoffLacking, func(g generated) { drop(t, g["v2/ProjectListResponse.json"], "definitions", "Project") }},
	} {
		g := compatible(t)
		tc.change(g)
		if got := witness(g.source().control(output, tc.control)); got != (codex.Witness{Code: tc.want}) {
			t.Error(name, got)
		}
	}
}

func TestResumeNeedsEverySentField(t *testing.T) {
	for _, key := range []string{"threadId", "excludeTurns", "cwd", "model", "sandbox", "approvalPolicy"} {
		g := compatible(t)
		both(g, "ThreadResumeParams", "", func(schema any) {
			record(child(schema, "properties"))[key] = map[string]any{"type": "integer"}
		})
		if got := witness(g.source().control(output, followup)); got.Code != codex.FollowupLacking {
			t.Error(key, got)
		}
	}
}

func TestControlRefusesFilesThatMoved(t *testing.T) {
	g, reads := compatible(t), 0
	// Lacking and moved is moved: nothing is said of what Codex lacks.
	for _, variant := range list(child(g["v2/ThreadItemsListResponse.json"], "definitions", "ThreadItem", "oneOf")) {
		delete(record(child(variant, "properties")), "clientId")
	}
	still := g.source()
	moving := source(func(name string) (file, error) {
		if name == "v2/ThreadStartResponse.json" {
			if reads++; reads == 2 {
				g[name]["title"] = "another"
			}
		}
		return still(name)
	})
	if got := witness(moving.control(output, message)); got.Code != codex.TaskSourceChanged {
		t.Error(got)
	}
}

func TestWitnessKeepsOnlyTheCodesOfATaskSource(t *testing.T) {
	if got := witness(codex.Witness{}, refuse(codex.VersionInvalid)); got.Code != codex.TaskSourceUnconfirmed {
		t.Error(got)
	}
	if got := witness(codex.Witness{}, errors.New("private")); got.Code != codex.TaskSourceUnconfirmed {
		t.Error(got)
	}
}

func TestControlsRefuseEveryUnusableShape(t *testing.T) {
	// One definition of the order stands in the client and in every file.
	orders := func(key string, value any) func(generated) {
		return func(g generated) {
			for _, schema := range g {
				if order := record(child(schema, "definitions", "SortDirection")); order != nil {
					order[key] = value
				}
			}
		}
	}
	params := func(change func(any)) func(generated) {
		return func(g generated) { both(g, "TurnInterruptParams", "", change) }
	}
	for name, tc := range map[string]struct {
		control control
		want    string
		change  func(generated)
	}{
		"no resume method": {followup, codex.FollowupLacking, func(g generated) {
			g["ClientRequest.json"]["oneOf"] = slices.DeleteFunc(list(g["ClientRequest.json"]["oneOf"]), func(candidate any) bool {
				return includes(child(candidate, "properties", "method", "enum"), "thread/resume")
			})
		}},
		"optional resume thread": {followup, codex.FollowupLacking, func(g generated) {
			both(g, "ThreadResumeParams", "", func(schema any) { record(schema)["required"] = []any{} })
		}},
		"no descending order": {followup, codex.FollowupLacking, orders("enum", []any{"asc"})},
		"an order of another": {followup, codex.FollowupLacking, orders("type", "integer")},
		"an order that is a text": {followup, codex.FollowupLacking, func(g generated) {
			both(g, "ThreadTurnsListParams", "", func(schema any) {
				record(child(schema, "properties"))["sortDirection"] = map[string]any{"type": "string"}
			})
		}},
		"no ascending order": {message, codex.MessageLacking, orders("enum", []any{"desc"})},
		"items take no order": {message, codex.MessageLacking, func(g generated) {
			both(g, "ThreadItemsListParams", "", func(schema any) { drop(t, schema, "properties", "sortDirection") })
		}},
		"no ID given back": {message, codex.MessageLacking, func(g generated) {
			for _, variant := range list(child(g["v2/ThreadItemsListResponse.json"], "definitions", "ThreadItem", "oneOf")) {
				delete(record(child(variant, "properties")), "clientId")
			}
		}},
		"a third field": {interrupt, codex.InterruptLacking, params(func(schema any) {
			record(child(schema, "properties"))["force"] = map[string]any{"type": "boolean"}
		})},
		"an optional turn": {interrupt, codex.InterruptLacking, params(func(schema any) { record(schema)["required"] = []any{"threadId"} })},
		"a turn that is no text": {interrupt, codex.InterruptLacking, params(func(schema any) {
			record(child(schema, "properties"))["turnId"] = map[string]any{"type": []any{"string", "null"}}
		})},
		"a reply that is no object": {interrupt, codex.InterruptLacking, func(g generated) { g["v2/TurnInterruptResponse.json"]["type"] = "string" }},
		"no interrupt method": {interrupt, codex.InterruptLacking, func(g generated) {
			g["ClientRequest.json"]["oneOf"] = slices.DeleteFunc(list(g["ClientRequest.json"]["oneOf"]), func(candidate any) bool {
				return includes(child(candidate, "properties", "method", "enum"), "turn/interrupt")
			})
		}},
	} {
		g := compatible(t)
		tc.change(g)
		if got := witness(g.source().control(output, tc.control)); got != (codex.Witness{Code: tc.want}) {
			t.Error(name, got)
		}
	}
}

// A saved proof is compared with its digest: other bytes and another version are
// another proof.
func TestDigestsMoveWithBytesAndVersion(t *testing.T) {
	g := compatible(t)
	before := witness(g.source().control(output, followup))
	g["v2/TurnStartResponse.json"]["description"] = "another revision"
	after := witness(g.source().control(output, followup))
	version := witness(g.source().control("codex-cli 0.153.5\n", followup))
	if before.BaseSchemaSHA256 == after.BaseSchemaSHA256 || before.SchemaSHA256 == after.SchemaSHA256 || after.SchemaSHA256 == version.SchemaSHA256 {
		t.Error(before, after, version)
	}
}

// unattendable lets every file that names them say that nobody is asked and that
// both temporary directories stay closed.
func unattendable(t *testing.T) generated {
	t.Helper()
	g := compatible(t)
	for _, schema := range g {
		if policy := record(child(schema, "definitions", "AskForApproval")); policy != nil {
			policy["enum"] = append(list(policy["enum"]), "never")
		}
		for _, variant := range list(child(schema, "definitions", "SandboxPolicy", "oneOf")) {
			if includes(child(variant, "properties", "type", "enum"), "workspaceWrite") {
				properties := record(child(variant, "properties"))
				properties["excludeTmpdirEnvVar"] = map[string]any{"type": "boolean", "default": false}
				properties["excludeSlashTmp"] = map[string]any{"type": "boolean", "default": false}
			}
		}
	}
	return g
}

func TestUnattendedAsksForNeverAndBothTemporaryDirectories(t *testing.T) {
	read := unattendable(t).source()
	for name, proof := range map[string]codex.Witness{"handoff": witness(read.handoff(output)), "follow-up": witness(read.control(output, followup)),
		"unattended": witness(read.control(output, unattended))} {
		if !proof.Supported() {
			t.Fatal(name, proof)
		}
	}
	for _, file := range []string{"ClientRequest.json", "v2/ThreadStartResponse.json"} {
		for name, change := range map[string]func(map[string]any){
			"never": func(defined map[string]any) {
				record(defined["AskForApproval"])["enum"] = []any{"untrusted", "on-request"}
			},
			"excludeTmpdirEnvVar": nil,
			"excludeSlashTmp":     nil,
		} {
			g := unattendable(t)
			defined := record(child(g[file], "definitions"))
			if change != nil {
				change(defined)
			} else {
				for _, variant := range list(child(defined["SandboxPolicy"], "oneOf")) {
					delete(record(child(variant, "properties")), name)
				}
			}
			// The request's own files stay those of the client schema.
			got := witness(g.source().control(output, unattended))
			if got != (codex.Witness{Code: codex.HandoffLacking}) {
				t.Error(file, " without ", name, " answered ", got)
			}
		}
	}
}
