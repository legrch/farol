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

func TestAnUnknownNativeReasonIsUnclassified(t *testing.T) {
	in := execution()
	in["code"], in["outcome"], in["nativeRefusalReason"] = "PROCESS_NATIVE_REFUSED", "refused", "something else"
	entry, ok := stored(t, in)
	if !ok || *entry.NativeRefusalReason != "unclassified" {
		t.Fatalf("%v", ok)
	}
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

func TestOnlyAConfirmedShellStartAcceptsItsBinding(t *testing.T) {
	for n, pair := range recordedRows(t).Executions {
		for _, want := range []string{compact(t, pair.Started), compact(t, pair.Observed)} {
			// The sender hands every row in with the reference it asked for.
			sent := strings.Replace(want, `"binding":"accepted"`, `"binding":"requested"`, 1)
			row, ok := Recorded([]byte(sent), nil, nil)
			if got := string(Marshal(row)); !ok || got != want {
				t.Fatalf("%d %v\n%s\n%s", n, ok, got, want)
			}
		}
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
