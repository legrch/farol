package probe

import "slices"

// handoffFiles are read, in this order, for the proof of a saved project handoff.
var handoffFiles = []string{
	"v2/ProjectListParams.json",
	"v2/ProjectListResponse.json",
	"v2/ThreadStartParams.json",
	"v2/ThreadStartResponse.json",
	"v2/TurnStartParams.json",
	"v2/TurnStartResponse.json",
	"v2/TurnSteerParams.json",
	"v2/TurnSteerResponse.json",
	"v2/ThreadReadParams.json",
	"v2/ThreadReadResponse.json",
	"v2/ThreadTurnsListParams.json",
	"v2/ThreadTurnsListResponse.json",
	"v2/ThreadItemsListParams.json",
	"v2/ThreadItemsListResponse.json",
}

var handoffMethods = [][2]string{
	{"project/list", "ProjectListParams"},
	{"thread/start", "ThreadStartParams"},
	{"thread/read", "ThreadReadParams"},
	{"thread/turns/list", "ThreadTurnsListParams"},
	{"thread/items/list", "ThreadItemsListParams"},
	{"turn/start", "TurnStartParams"},
	{"turn/steer", "TurnSteerParams"},
}

// handoffFields are the file, the definition in it or none, the property and its
// shape.
var handoffFields = [][4]string{
	{"ProjectListParams", "", "cursor", "string|null"},
	{"ProjectListParams", "", "limit", "integer|null"},
	{"ProjectListResponse", "", "data", "array:Project"},
	{"ProjectListResponse", "", "nextCursor", "string|null"},
	{"ThreadStartParams", "", "projectId", "string|null"},
	{"ThreadStartParams", "", "cwd", "string|null"},
	{"ThreadStartParams", "", "ephemeral", "boolean|null"},
	{"ThreadStartParams", "", "model", "string|null"},
	{"ThreadStartParams", "", "allowProviderModelFallback", "boolean"},
	{"ThreadStartParams", "", "sandbox", "nullable-ref:SandboxMode"},
	{"ThreadStartParams", "", "approvalPolicy", "nullable-ref:AskForApproval"},
	{"ThreadStartResponse", "", "thread", "ref:Thread"},
	{"ThreadStartResponse", "", "cwd", "ref:AbsolutePathBuf"},
	{"ThreadStartResponse", "", "model", "string"},
	{"ThreadStartResponse", "", "sandbox", "ref:SandboxPolicy"},
	{"ThreadStartResponse", "", "approvalPolicy", "ref:AskForApproval"},
	{"TurnStartParams", "", "threadId", "string"},
	{"TurnStartParams", "", "input", "array:UserInput"},
	{"TurnStartParams", "", "cwd", "string|null"},
	{"TurnStartParams", "", "model", "string|null"},
	{"TurnStartParams", "", "effort", "nullable-ref:ReasoningEffort"},
	{"TurnStartParams", "", "sandboxPolicy", "nullable-ref:SandboxPolicy"},
	{"TurnStartParams", "", "approvalPolicy", "nullable-ref:AskForApproval"},
	{"TurnStartResponse", "", "turn", "ref:Turn"},
	{"TurnSteerParams", "", "threadId", "string"},
	{"TurnSteerParams", "", "expectedTurnId", "string"},
	{"TurnSteerParams", "", "input", "array:UserInput"},
	{"TurnSteerParams", "", "clientUserMessageId", "string|null"},
	{"TurnSteerResponse", "", "turnId", "string"},
	{"ThreadReadParams", "", "threadId", "string"},
	{"ThreadReadParams", "", "includeTurns", "boolean"},
	{"ThreadReadResponse", "", "thread", "ref:Thread"},
	{"ThreadTurnsListParams", "", "threadId", "string"},
	{"ThreadTurnsListParams", "", "cursor", "string|null"},
	{"ThreadTurnsListParams", "", "limit", "integer|null"},
	{"ThreadTurnsListParams", "", "itemsView", "nullable-ref:TurnItemsView"},
	{"ThreadTurnsListResponse", "", "nextCursor", "string|null"},
	{"ThreadItemsListParams", "", "threadId", "string"},
	{"ThreadItemsListParams", "", "turnId", "string|null"},
	{"ThreadItemsListParams", "", "limit", "integer|null"},
	{"ThreadItemsListResponse", "", "nextCursor", "string|null"},
	{"ProjectListResponse", "Project", "id", "string"},
	{"ProjectListResponse", "Project", "roots", "array:ProjectRoot"},
	{"ProjectListResponse", "ProjectRoot", "path", "ref:AbsolutePathBuf"},
	{"ThreadStartResponse", "Thread", "id", "string"},
	{"ThreadStartResponse", "Thread", "projectId", "string|null"},
	{"ThreadStartResponse", "Thread", "cwd", "ref:AbsolutePathBuf"},
	{"ThreadStartResponse", "Thread", "model", "string|null"},
	{"TurnStartResponse", "Turn", "id", "string"},
	{"ThreadReadResponse", "Thread", "id", "string"},
	{"ThreadReadResponse", "Thread", "projectId", "string|null"},
	{"ThreadReadResponse", "Thread", "cwd", "ref:AbsolutePathBuf"},
	{"ThreadReadResponse", "Thread", "model", "string|null"},
	{"ThreadReadResponse", "Thread", "name", "string|null"},
}

// handoffRequired are the objects that always carry the named members.
var handoffRequired = []struct {
	file       string
	definition string
	names      []string
}{
	{"ProjectListResponse", "", []string{"data"}},
	{"ProjectListResponse", "Project", []string{"id", "roots"}},
	{"ProjectListResponse", "ProjectRoot", []string{"path"}},
	{"ThreadStartResponse", "", []string{"thread", "cwd", "model", "sandbox", "approvalPolicy"}},
	{"ThreadStartResponse", "Thread", []string{"id", "projectId", "cwd"}},
	{"TurnStartParams", "", []string{"threadId", "input"}},
	{"TurnStartResponse", "", []string{"turn"}},
	{"TurnStartResponse", "Turn", []string{"id"}},
	{"TurnSteerParams", "", []string{"threadId", "expectedTurnId", "input"}},
	{"TurnSteerResponse", "", []string{"turnId"}},
	{"ThreadReadParams", "", []string{"threadId"}},
	{"ThreadReadResponse", "", []string{"thread"}},
	{"ThreadReadResponse", "Thread", []string{"id", "projectId", "cwd"}},
	{"ThreadTurnsListParams", "", []string{"threadId"}},
	{"ThreadTurnsListResponse", "", []string{"data"}},
	{"ThreadItemsListParams", "", []string{"threadId"}},
	{"ThreadItemsListResponse", "", []string{"data"}},
}

// schemas are the read files by name.
type schemas map[string]map[string]any

// of is a file of the second protocol version, or one definition in it.
func (s schemas) of(file, definition string) any {
	schema, read := s["v2/"+file+".json"]
	switch {
	case !read:
		return missing{}
	case definition == "":
		return schema
	}
	return child(schema, "definitions", definition)
}

// handsOff reports every request, answer and value that a saved project handoff
// sends or reads.
func handsOff(client any, read schemas) bool {
	for _, method := range handoffMethods {
		if !requests(client, method[0], method[1], read.of(method[1], "")) {
			return false
		}
	}
	for _, field := range handoffFields {
		if !shaped(child(read.of(field[0], field[1]), "properties", field[2]), field[3]) {
			return false
		}
	}
	for _, object := range handoffRequired {
		schema := read.of(object.file, object.definition)
		if child(schema, "type") != any("object") || !required(schema, object.names...) {
			return false
		}
	}
	return itemsCursor(read.of("ThreadItemsListParams", "")) && turnRows(read.of("ThreadTurnsListResponse", "")) &&
		itemRows(read.of("ThreadItemsListResponse", "")) && values(client, read)
}

// itemsCursor: the consumer sends only null and the texts it was given. A newer
// host may take item anchors beside them, which must not restrict the texts.
func itemsCursor(schema any) bool {
	cursor := child(schema, "properties", "cursor")
	if shaped(cursor, "string|null") {
		return true
	}
	only := func(value any, keyword string) bool {
		object := record(value)
		for key := range object {
			if key != keyword && !slices.Contains([]string{"description", "title", "default", "$comment"}, key) {
				return false
			}
		}
		return object != nil
	}
	either := func(union any, keyword, value string) bool {
		return slices.ContainsFunc(list(child(union, "anyOf")), func(part any) bool {
			return only(part, keyword) && child(part, keyword) == any(value)
		})
	}
	anchored := child(schema, "definitions", "ThreadItemsListCursor")
	return only(cursor, "anyOf") && len(list(child(cursor, "anyOf"))) == 2 &&
		either(cursor, "$ref", definitions+"ThreadItemsListCursor") && either(cursor, "type", "null") &&
		only(anchored, "anyOf") && either(anchored, "type", "string")
}

// turnRows: the rows are proven by the definition their reference names, which a
// Codex may call other than Turn.
func turnRows(schema any) bool {
	data := child(schema, "properties", "data")
	name := referred(child(data, "items", "$ref"))
	row := child(schema, "definitions", name)
	return name != "" && shaped(data, "array:"+name) && child(row, "type") == any("object") && required(row, "id", "status") &&
		shaped(child(row, "properties", "id"), "string") && shaped(child(row, "properties", "status"), "ref:TurnStatus")
}

// itemRows: as turnRows does, the entries are proven by the definition their
// reference names, and what an entry holds by itemVariants.
func itemRows(schema any) bool {
	data := child(schema, "properties", "data")
	name := referred(child(data, "items", "$ref"))
	row := child(schema, "definitions", name)
	_, known := itemVariants(schema)
	return known && name != "" && shaped(data, "array:"+name) && child(row, "type") == any("object") && required(row, "item", "turnId") &&
		shaped(child(row, "properties", "turnId"), "string")
}

// itemVariants are all that the item of an entry may be. An entry holds a
// ThreadItem, or a definition that is any of exactly ThreadItem and objects
// whose variants each name their type, as ThreadItem's own do. False for an item
// that could be anything else.
func itemVariants(schema any) (variants []any, known bool) {
	row := child(schema, "definitions", referred(child(schema, "properties", "data", "items", "$ref")))
	item := child(row, "properties", "item")
	variants = slices.Clone(list(child(schema, "definitions", "ThreadItem", "oneOf")))
	if slices.ContainsFunc(variants, func(variant any) bool { return !itemVariant(variant) }) {
		return nil, false
	}
	if shaped(item, "ref:ThreadItem") {
		return variants, true
	}
	items := 0
	for _, member := range list(child(schema, "definitions", referred(child(item, "$ref")), "anyOf")) {
		if child(member, "$ref") == any(definitions+"ThreadItem") && len(record(member)) == 1 {
			items++
			continue
		}
		if child(member, "type") != any("object") || present(child(member, "$ref")) || present(child(member, "allOf")) || present(child(member, "anyOf")) {
			return nil, false
		}
		beside := []any{member}
		if present(child(member, "oneOf")) {
			beside = list(child(member, "oneOf"))
		}
		for _, variant := range beside {
			if !itemVariant(variant) {
				return nil, false
			}
			variants = append(variants, variant)
		}
	}
	return variants, items == 1
}

// itemVariant is an object that names its type, always carries it and takes
// nothing from elsewhere. The one composition it may have is an anyOf that asks
// for more of the same object, as the image of an imageGeneration item does.
func itemVariant(variant any) bool {
	composed := func(value any, keywords ...string) bool {
		return slices.ContainsFunc(keywords, func(keyword string) bool { return present(child(value, keyword)) })
	}
	return child(variant, "type") == any("object") && len(list(child(variant, "properties", "type", "enum"))) != 0 && required(variant, "type") &&
		!composed(variant, "$ref", "allOf", "oneOf") &&
		!slices.ContainsFunc(list(child(variant, "anyOf")), func(part any) bool {
			return child(part, "type") != any("object") || present(child(part, "properties", "type")) || composed(part, "$ref", "allOf", "anyOf", "oneOf")
		})
}

// everyItem reports that every variant of this type holds, wherever it stands.
func everyItem(variants []any, name string, holds func(any) bool) bool {
	return !slices.ContainsFunc(variants, func(variant any) bool {
		return includes(child(variant, "properties", "type", "enum"), name) && !holds(variant)
	})
}

// identified reports an item that always carries a text ID and its type.
func identified(item any) bool {
	return required(item, "id", "type") && shaped(child(item, "properties", "id"), "string")
}

func sandboxes(schema any) bool {
	writing := writingSandbox(schema)
	return slices.ContainsFunc(list(child(schema, "oneOf")), func(variant any) bool {
		return sandboxVariant(variant, "readOnly") && shaped(child(variant, "properties", "networkAccess"), "boolean")
	}) &&
		shaped(child(writing, "properties", "networkAccess"), "boolean") &&
		shaped(child(writing, "properties", "writableRoots"), "array:AbsolutePathBuf")
}

// sandboxVariant is an object that is typed by that mode.
func sandboxVariant(variant any, mode string) bool {
	return child(variant, "type") == any("object") && includes(child(variant, "properties", "type", "enum"), mode) &&
		child(variant, "properties", "type", "type") == any("string") && required(variant, "type")
}

// writingSandbox is the one variant that names workspaceWrite, which everything
// asked of that mode is read from. It is missing where two name it.
func writingSandbox(schema any) any {
	named := slices.DeleteFunc(slices.Clone(list(child(schema, "oneOf"))), func(variant any) bool {
		return !includes(child(variant, "properties", "type", "enum"), "workspaceWrite")
	})
	if len(named) != 1 || !sandboxVariant(named[0], "workspaceWrite") {
		return missing{}
	}
	return named[0]
}

func values(client any, read schemas) bool {
	defined := child(client, "definitions")
	items, _ := itemVariants(read.of("ThreadItemsListResponse", ""))
	answers := func(item any) bool {
		return identified(item) && required(item, "text") && shaped(child(item, "properties", "text"), "string") &&
			shaped(child(item, "properties", "phase"), "nullable-ref:MessagePhase")
	}
	for _, source := range []any{defined, child(read.of("ThreadStartResponse", ""), "definitions"),
		child(read.of("ProjectListResponse", ""), "definitions"), child(read.of("ThreadReadResponse", ""), "definitions")} {
		if child(source, "AbsolutePathBuf", "type") != any("string") {
			return false
		}
	}
	return admits(child(defined, "SandboxMode"), "read-only", "workspace-write") &&
		admits(child(defined, "AskForApproval"), "untrusted", "on-request") &&
		admits(child(defined, "TurnItemsView"), "notLoaded") &&
		child(defined, "ReasoningEffort", "type") == any("string") &&
		ofType(child(defined, "UserInput", "oneOf"), "text", func(input any) bool {
			return child(input, "type") == any("object") && child(input, "properties", "text", "type") == any("string") && required(input, "type", "text")
		}) &&
		ofType(items, "agentMessage", answers) && everyItem(items, "agentMessage", answers) && everyItem(items, "userMessage", identified) &&
		admits(read.of("ThreadItemsListResponse", "MessagePhase"), "final_answer") &&
		sandboxes(child(defined, "SandboxPolicy")) && sandboxes(read.of("ThreadStartResponse", "SandboxPolicy")) &&
		admits(read.of("ThreadTurnsListResponse", "TurnStatus"), "completed", "interrupted", "failed", "inProgress")
}

// closes reports a workspace-write sandbox that can be told to leave both
// temporary directories closed.
func closes(schema any) bool {
	writing := writingSandbox(schema)
	return shaped(child(writing, "properties", "excludeTmpdirEnvVar"), "boolean") &&
		shaped(child(writing, "properties", "excludeSlashTmp"), "boolean")
}
