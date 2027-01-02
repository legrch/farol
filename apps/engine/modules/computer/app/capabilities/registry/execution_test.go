package registry

import (
	"context"
	"reflect"
	"strings"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

// What a call is told when its connection ends under it. When that is, the owner
// of the connection decides.
func TestShutdownTranscripts(t *testing.T) {
	transcripts := object(read(t, golden+"sessions/shutdown.json"))
	compared := 0
	for _, name := range transcripts.Keys() {
		value, _ := transcripts.Member(name)
		r := recorded(t, object(value))
		if !strings.Contains(name, "after the grace") && !strings.Contains(name, "never answered") {
			continue
		}
		s := r.open(t)
		for i, params := range r.calls {
			compared++
			said := r.results[i].At("structuredContent")
			s.gate.fail = func(string) (string, string, bool) { return said.Text("status"), said.Text("code"), true }
			s.call(t, params.Text("name"), arguments(params), r.results[i])
		}
		if len(s.engine.asked) != 0 || len(s.log.ended) != len(r.calls) {
			t.Error(name, s.engine.asked, len(s.log.ended))
		}
	}
	if compared < 6 {
		t.Errorf("%d calls", compared)
	}
}

// What the log is told of a call names whose it is, where it was and which
// command it was about, and never what was asked.
func TestCallsAreRecorded(t *testing.T) {
	r := recorded(t, object(read(t, golden+"sessions/tools-success.json")))
	file := `"workspaceId":"workspace","relativePath":"a.ts"`
	shell := `{"operationId":"op-1","workspaceId":"workspace","relativeCwd":".","command":" git status","write":false}`
	place := clientport.JournalTarget{
		WorkspaceID:  "workspace",
		RelativePath: ".",
		Command:      "git",
	}
	for name, test := range map[string]struct {
		before     string
		tool       string
		arguments  string
		want       clientport.LogCall
		identified bool
		changes    bool
	}{
		"a read": {"", "computer_workspace_read", `{` + file + `}`, clientport.LogCall{Target: clientport.JournalTarget{
			WorkspaceID:  "workspace",
			RelativePath: "a.ts",
		}}, true, false},
		"a write": {"", "computer_workspace_write", `{"operationId":"w",` + file + `,"content":"x","expectedSha256":null}`, clientport.LogCall{Target: clientport.JournalTarget{
			WorkspaceID:  "workspace",
			RelativePath: "a.ts",
		}}, false, true},
		"no target": {"", "computer_workspace_catalogue", `{}`, clientport.LogCall{}, false, false},
		"a start": {"", "computer_shell_start", shell, clientport.LogCall{
			Target:      place,
			OperationID: "op-1",
		}, false, true},
		"an unknown": {"", "computer_shell_read", `{"operationId":"op-1","handle":"HANDLE"}`, clientport.LogCall{
			Target:    clientport.JournalTarget{Unstarted: true},
			SubjectID: "op-1",
		}, false, false},
		"its look": {shell, "computer_shell_read", `{"operationId":"op-1","handle":"HANDLE"}`, clientport.LogCall{
			Target:    place,
			SubjectID: "op-1",
		}, false, false},
		"its cancel": {shell, "computer_shell_cancel", `{"cancelOperationId":"op-2","operationId":"op-1","handle":"HANDLE"}`, clientport.LogCall{
			Target:      place,
			OperationID: "op-2",
			SubjectID:   "op-1",
		}, false, true},
	} {
		s := open(t, r.capabilities, nil)
		s.gate.fail = func(string) (string, string, bool) { return "unknown", "lost", true }
		handle := strings.Repeat("a", 43)
		if test.before != "" {
			s.locked(func(starts *ledger[start]) { starts.add("op-1", &start{target: place}) })
		}
		if _, err := s.Call(context.Background(), capabilityport.CallParams{
			Name:      test.tool,
			Arguments: []byte(strings.ReplaceAll(test.arguments, "HANDLE", handle)),
		}); err != nil {
			t.Fatal(name, err)
		}
		if len(s.log.begun) != 1 || len(s.log.ended) != 1 {
			t.Errorf("%s: %d begun, %d ended", name, len(s.log.begun), len(s.log.ended))
			continue
		}
		got := s.log.begun[0]
		if (got.RequestID != "") != test.identified || s.gate.last.Changes != test.changes {
			t.Errorf("%s: %+v %+v", name, got, s.gate.last)
		}
		got.RequestID = ""
		test.want.Source, test.want.Kind = "ChatGPT", test.tool
		if !reflect.DeepEqual(got, test.want) {
			t.Errorf("%s: %+v, want %+v", name, got, test.want)
		}
	}
}

// The connection ends after the request went out.
func TestLostReplies(t *testing.T) {
	transcripts := object(read(t, golden+"sessions/lost-reply.json"))
	for _, name := range transcripts.Keys() {
		value, _ := transcripts.Member(name)
		r := recorded(t, object(value))
		s := open(t, r.capabilities, r.exchanges)
		raw, err := s.Call(context.Background(), capabilityport.CallParams{
			Name:      name,
			Arguments: arguments(r.calls[0]),
		})
		if err != nil || s.engine.compare(r.results[0], string(raw)) != nil {
			t.Errorf("%s: %s %v", name, raw, err)
		}
		if len(s.engine.asked) != 1 {
			t.Errorf("%s: asked %v", name, s.engine.asked)
		}
	}
}

// A label that is no name gives way to the workspace's ID.
func TestReadOnlyNamesTheWorkspace(t *testing.T) {
	r := recorded(t, object(read(t, golden+"sessions/read-only.json")))
	for label, want := range map[string]string{
		"":                       "workspace",
		"Mine":                   "Mine",
		"a\nb":                   "workspace",
		strings.Repeat("é", 121): "workspace",
	} {
		s := r.open(t)
		s.labels["workspace"] = label
		raw, err := s.Call(context.Background(), capabilityport.CallParams{
			Name:      r.calls[0].Text("name"),
			Arguments: arguments(r.calls[0]),
		})
		if err != nil || !strings.Contains(string(raw), "Workspace "+want+" is Read only.") {
			t.Errorf("%q: %s %v", label, raw, err)
		}
	}
}
