package audit

import (
	"encoding/json"
	"strings"
	"testing"
)

const identifier = "11111111-2222-4333-8444-555555555555"

func valid() map[string]any {
	return map[string]any{"id": identifier, "at": 1, "source": "You", "kind": "general.update", "target": map[string]any{}, "outcome": "done", "code": nil, "durationMs": 1}
}

func execution() map[string]any {
	in := valid()
	maps := map[string]any{"schema": "farol.operation/2", "operationRef": nil, "subjectRef": nil, "timing": nil, "exit": nil, "executionFacts": nil}
	for key, value := range maps {
		in[key] = value
	}
	return in
}

func stored(t *testing.T, in map[string]any) (Entry, bool) {
	t.Helper()
	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	return Stored(raw, nil)
}

func TestTheSchemaIsClosed(t *testing.T) {
	if _, ok := stored(t, valid()); !ok {
		t.Fatal("a plain entry is refused")
	}
	if _, ok := stored(t, execution()); !ok {
		t.Fatal("an execution entry is refused")
	}
	for name, change := range map[string]func(map[string]any){
		"unknown key":       func(in map[string]any) { in["extra"] = 1 },
		"missing code":      func(in map[string]any) { delete(in, "code") },
		"unknown kind":      func(in map[string]any) { in["kind"] = "not.a.kind" },
		"unknown code":      func(in map[string]any) { in["code"] = "NOT_A_CODE" },
		"unknown schema":    func(in map[string]any) { in["schema"] = "farol.operation/3" },
		"null duration":     func(in map[string]any) { in["durationMs"] = nil },
		"negative time":     func(in map[string]any) { in["at"] = -1 },
		"fraction":          func(in map[string]any) { in["at"] = 1.5 },
		"not a uuid":        func(in map[string]any) { in["id"] = "x" },
		"unknown source":    func(in map[string]any) { in["source"] = "Else" },
		"unknown outcome":   func(in map[string]any) { in["outcome"] = "ok" },
		"target key":        func(in map[string]any) { in["target"] = map[string]any{"path": "a"} },
		"raw handle":        func(in map[string]any) { in["target"] = map[string]any{"handle": "h"} },
		"lone diagnostic":   func(in map[string]any) { in["diagnosticBinding"] = strings.Repeat("a", 64) },
		"native outside v2": func(in map[string]any) { in["nativeRefusalReason"] = "cwd_fence" },
	} {
		in := valid()
		change(in)
		if _, ok := stored(t, in); ok {
			t.Errorf("%s accepted", name)
		}
	}
	for name, change := range map[string]map[string]any{
		"native without refusal": {"nativeRefusalReason": "cwd_fence"},
		"exit above 255":         {"exit": map[string]any{"kind": "code", "value": 256}},
		"signal zero":            {"exit": map[string]any{"kind": "signal", "value": 0}},
		"long build":             {"operationRef": map[string]any{"owner": "release", "operationId": "o", "buildId": strings.Repeat("b", 121), "runtimeId": "r", "binding": "accepted"}},
		"control in excerpt": {"auditDetails": map[string]any{"command": map[string]any{"state": "filtered", "text": "a\u0007"},
			"stdout": map[string]any{"state": "filtered"}, "stderr": map[string]any{"state": "filtered"}}},
	} {
		in := execution()
		for key, value := range change {
			in[key] = value
		}
		if _, ok := stored(t, in); ok {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestNativeReasonStorage(t *testing.T) {
	in := execution()
	in["code"], in["outcome"] = "PROCESS_NATIVE_REFUSED", "refused"
	for _, reason := range []string{
		"admission_policy", "confinement_policy", "executable_integrity", "workspace_root_identity", "cwd_fence",
		"directory_policy", "filesystem_policy", "runtime_integrity", "helper_preflight", "unclassified",
		"", "future", "/private/path",
	} {
		want := reason
		if reason == "" || reason == "future" || reason == "/private/path" {
			want = "unclassified"
		}
		in["nativeRefusalReason"] = reason
		entry, ok := stored(t, in)
		if !ok || entry.NativeRefusalReason == nil || string(Marshal(*entry.NativeRefusalReason)) != `"`+want+`"` {
			t.Errorf("stored reason for %q: %v", reason, entry.NativeRefusalReason)
		}
	}
}

// Recorded reads one stored row as an observed event resolves it.
func Recorded(raw []byte, workspace *string, labels []Label) (Entry, bool) {
	in, ok := members(raw)
	if !ok {
		return Entry{}, false
	}
	entry, ok := resolved(in, workspace, labels)
	accept(entry)
	return entry, ok
}

func TestARecordedEntryIsResolvedAgainstTheOwnersIndex(t *testing.T) {
	in := valid()
	in["target"] = map[string]any{"relativePath": "a/b"}
	raw, _ := json.Marshal(in)
	labels := []Label{{"ws", "Project"}}
	id, other := "ws", "ws "
	entry, ok := Recorded(raw, &id, labels)
	if !ok || *entry.Target.Workspace != "Project" || *entry.Target.WorkspaceIdentity != Identity("ws") || *entry.Target.RelativePath != "a/b" {
		t.Fatalf("%+v %v", entry.Target, ok)
	}
	entry, ok = Recorded(raw, &other, labels)
	if !ok || *entry.Target.Workspace != unknownWorkspace || entry.Target.WorkspaceIdentity != nil || entry.Target.RelativePath != nil {
		t.Fatalf("%+v %v", entry.Target, ok)
	}
	entry, ok = Recorded(raw, nil, labels)
	if !ok || entry.Target.Workspace != nil || entry.Target.RelativePath != nil {
		t.Fatalf("%+v %v", entry.Target, ok)
	}
	in["target"] = map[string]any{"workspaceIdentity": Identity("ws")}
	raw, _ = json.Marshal(in)
	if _, ok := Recorded(raw, nil, labels); ok {
		t.Fatal("a writer supplied an identity")
	}
}

func TestAStoredLineKeepsItsTimeAndAStoredLabelItsShape(t *testing.T) {
	raw, _ := json.Marshal(valid())
	if at, ok := Time(raw); !ok || at != 1 {
		t.Fatal(at, ok)
	}
	if _, ok := Time([]byte("{")); ok {
		t.Fatal("torn")
	}
	if label, ok := StoredLabel("ws", []byte("5")); !ok || label.Label != unrepresentable {
		t.Fatal(label, ok)
	}
	if _, ok := StoredLabel("bad!", []byte(`"x"`)); ok {
		t.Fatal("bad identifier")
	}
}

// What a stored line says of its workspace holds only as far as its identity
// is proven by a current label: the support report reads these lines.
func TestAStoredLineKeepsNoNameItsIdentityDoesNotProve(t *testing.T) {
	labels := []Label{{"w", "Owner Docs"}}
	line := func(target map[string]any) Target {
		in := valid()
		in["target"] = target
		raw, _ := json.Marshal(in)
		entry, ok := Stored(raw, labels)
		if !ok {
			t.Fatal(string(raw))
		}
		return entry.Target
	}
	for _, name := range []string{"My private sentence", "Owner Docs\n", "w"} {
		for _, identity := range []any{nil, Identity("removed")} {
			target := map[string]any{"workspace": name, "relativePath": "private notes.txt"}
			if identity != nil {
				target["workspaceIdentity"] = identity
			}
			got := line(target)
			if got.Workspace == nil || *got.Workspace != unknownWorkspace || got.WorkspaceIdentity != nil || got.RelativePath != nil {
				t.Fatalf("%q %+v", name, got)
			}
		}
	}
	got := line(map[string]any{"workspace": "An old name", "workspaceIdentity": Identity("w"), "relativePath": "README.md"})
	if *got.Workspace != "Owner Docs" || *got.WorkspaceIdentity != Identity("w") || *got.RelativePath != "README.md" {
		t.Fatalf("%+v", got)
	}
}

// A journal of an earlier build holds actions that nothing writes any more.
func TestTheActionsOfTheFullCheckAreStillRead(t *testing.T) {
	for _, kind := range []string{"chatgpt.run-deep-test", "chatgpt.deep-test-status", "chatgpt.ack-deep-test"} {
		in := valid()
		in["kind"] = kind
		if got, ok := stored(t, in); !ok || got.Kind != kind {
			t.Error(kind, got, ok)
		}
	}
}

func TestReadDiagnosticPairs(t *testing.T) {
	allowed := map[Diagnostic]bool{
		{"policy", "policy_denied"}:          true,
		{"root", "unsafe_root"}:              true,
		{"root", "os_permission_denied"}:     true,
		{"ancestor", "link_not_supported"}:   true,
		{"ancestor", "os_permission_denied"}: true,
		{"target", "link_not_supported"}:     true,
		{"target", "hardlink_not_supported"}: true,
		{"target", "os_permission_denied"}:   true,
	}
	for _, stage := range []string{"policy", "root", "ancestor", "target", "future", ""} {
		for _, reason := range []string{"policy_denied", "unsafe_root", "os_permission_denied", "link_not_supported", "hardlink_not_supported", "future", "", "/private/path"} {
			pair := Diagnostic{Stage: stage, Reason: reason}
			got, ok := parseDiagnostic(Marshal(pair))
			if ok != allowed[pair] || ok && got != pair {
				t.Errorf("%+v: %v, %+v", pair, ok, got)
			}
		}
	}
	for _, raw := range []string{`{}`, `{"stage":"root"}`, `{"reason":"unsafe_root"}`, `{"stage":"root","reason":"unsafe_root","path":"x"}`, `{"stage":"root","reason":null}`} {
		if _, ok := parseDiagnostic([]byte(raw)); ok {
			t.Errorf("accepted %s", raw)
		}
	}
}
