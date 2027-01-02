package response

import (
	"strings"
	"testing"
)

func TestWorkspace(t *testing.T) {
	const refusal = "ComputerRefusal"
	read := call(t, "", `{"workspaceId":"w","relativePath":"a","range":{"offset":"0"}}`)
	search := call(t, "", `{"workspaceId":"w","relativePath":"sub"}`)
	list := call(t, "", `{"workspaceId":"w"}`)
	at := func(c Call, answers string, reply Reply) Verdict { return Workspace(c, reply, answers, refusal, every) }
	text := func(bytes, text string) Reply {
		return ok(t, `{"workspaceId":"w","relativePath":"a","bytes":"`+bytes+`","text":"`+text+`"}`)
	}
	found := func(path, line string) Reply {
		return ok(t, `{"workspaceId":"w","relativePath":"sub","matches":[{"path":"`+path+`","line":"`+line+`","text":"x"}]}`)
	}
	names := func(entries string) Reply { return ok(t, `{"workspaceId":"w","entries":`+entries+`}`) }
	refused := func(code, data string) Reply {
		return Reply{
			Status: "refused",
			Code:   code,
			Held:   true,
			Data:   decoded(t, data),
		}
	}
	digest := strings.Repeat("a", 64)
	verdicts(t, cases{
		"read":           {at(read, "ComputerReadResponse", text("2", "é")), "ok"},
		"another length": {at(read, "ComputerReadResponse", text("3", "é")), "unknown " + invalidWorkspace},
		"another file":   {at(read, "ComputerReadResponse", ok(t, `{"workspaceId":"w","relativePath":"b","bytes":"0","text":""}`)), "unknown " + crossedWorkspace},
		"a code with ok": {at(read, "ComputerReadResponse", Reply{
			Status: "ok",
			Code:   "X",
			Held:   true,
			Data:   decoded(t, `{}`),
		}), "unknown " + invalidWorkspace},
		"no data": {at(read, "ComputerReadResponse", Reply{Status: "ok"}), "unknown " + invalidWorkspace},
		"no code": {at(read, "ComputerReadResponse", Reply{Status: "refused"}), "unknown " + invalidWorkspace},
		"plain refusal": {at(read, "ComputerReadResponse", Reply{
			Status: "unavailable",
			Code:   "X",
		}), "unavailable X"},
		"unavailable with data": {at(read, "ComputerReadResponse", Reply{
			Status: "unavailable",
			Code:   "X",
			Held:   true,
			Data:   decoded(t, `{}`),
		}), "unknown " + invalidWorkspace},
		"refusal":                {at(read, "ComputerReadResponse", refused("X", `{"code":"X"}`)), "refused X"},
		"refusal of another":     {at(read, "ComputerReadResponse", refused("X", `{"code":"X","request":{"workspaceId":"v"}}`)), "unknown " + crossedWorkspace},
		"refusal by two codes":   {at(read, "ComputerReadResponse", refused("X", `{"code":"Y"}`)), "unknown " + crossedWorkspace},
		"half a diagnostic":      {at(read, "ComputerReadResponse", refused("X", `{"code":"X","stage":"root"}`)), "unknown " + crossedWorkspace},
		"a diagnostic":           {at(read, "ComputerReadResponse", refused("WORKSPACE_PATH_REFUSED", `{"code":"WORKSPACE_PATH_REFUSED","source":"native-workspace","stage":"root","reason":"unsafe_root","diagnosticBinding":"`+digest+`"}`)), "refused WORKSPACE_PATH_REFUSED"},
		"match":                  {at(search, "ComputerSearchResponse", found("sub/a", "1")), "ok"},
		"match outside":          {at(search, "ComputerSearchResponse", found("subway/a", "1")), "unknown " + invalidWorkspace},
		"match on line 0":        {at(search, "ComputerSearchResponse", found("sub/a", "0")), "unknown " + invalidWorkspace},
		"match past safe":        {at(search, "ComputerSearchResponse", found("sub/a", "9007199254740992")), "unknown " + invalidWorkspace},
		"names":                  {at(list, "ComputerListResponse", names(`["a","b/"]`)), "ok"},
		"non-string name":        {at(list, "ComputerListResponse", names(`["a",7]`)), "unknown " + invalidWorkspace},
		"a name twice":           {at(list, "ComputerListResponse", names(`["a","a/"]`)), "unknown " + invalidWorkspace},
		"a name with a path":     {at(list, "ComputerListResponse", names(`["a/b"]`)), "unknown " + invalidWorkspace},
		"no names":               {at(list, "ComputerListResponse", names(`null`)), "unknown " + invalidWorkspace},
		"catalogue":              {at(call(t, "", `{}`), "ComputerCatalogueResponse", ok(t, `{"workspaces":[{"workspaceId":"w","root":{},"approvedRoot":{}},{"workspaceId":"v","refusal":"X"}]}`)), "ok"},
		"neither form":           {at(call(t, "", `{}`), "ComputerCatalogueResponse", ok(t, `{"workspaces":[{"workspaceId":"w","root":{}}]}`)), "unknown " + invalidWorkspace},
		"a workspace twice":      {at(call(t, "", `{}`), "ComputerCatalogueResponse", ok(t, `{"workspaces":[{"workspaceId":"w","refusal":"X"},{"workspaceId":"w","refusal":"X"}]}`)), "unknown " + invalidWorkspace},
		"instructions":           {at(list, "ComputerBootstrapResponse", ok(t, `{"workspaceId":"w","complete":true,"instructions":[{"bytes":"1","text":"a"}]}`)), "ok"},
		"instructions of a size": {at(list, "ComputerBootstrapResponse", ok(t, `{"workspaceId":"w","complete":true,"instructions":[{"bytes":"2","text":"a"}]}`)), "unknown " + invalidWorkspace},
		"falsely incomplete":     {at(list, "ComputerBootstrapResponse", ok(t, `{"workspaceId":"w","complete":false,"instructions":[]}`)), "unknown " + invalidWorkspace},
	})
	if marked := at(read, "ComputerReadResponse", text("5", "é")); !marked.Data.Flag("byteOrderMark") {
		t.Error("the mark is not said")
	}
}

func TestDiagnostic(t *testing.T) {
	digest := strings.Repeat("a", 64)
	valid := `{"code":"WORKSPACE_PATH_REFUSED","source":"native-workspace","stage":"policy","reason":"policy_denied","diagnosticBinding":"` + digest + `"}`
	if !diagnosed(decoded(t, valid)) {
		t.Fatal("valid diagnostic refused")
	}
	for _, pair := range [][2]string{{"policy_denied", "unsafe_root"}, {"policy", "target"}, {"native-workspace", "other"}, {"WORKSPACE_PATH_REFUSED", "X"}, {digest, "invalid"}, {"policy_denied", ""}} {
		if diagnosed(decoded(t, strings.Replace(valid, pair[0], pair[1], 1))) {
			t.Errorf("accepted %v", pair)
		}
	}
}
