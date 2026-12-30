package registry

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// How a look at a running command waits, by the test's own clock.
func TestLooksAtACommand(t *testing.T) {
	transcripts := object(read(t, golden+"sessions/shell-read.json"))
	for _, name := range transcripts.Keys() {
		value, _ := transcripts.Member(name)
		r := recorded(t, object(value))
		s := r.open(t)
		for i, params := range r.calls {
			s.engine.again = r.waits[i] != "< 1 s"
			began := s.clock.Now()
			s.call(t, params.Text("name"), arguments(params), r.results[i])
			waited := s.clock.Now().Sub(began)
			within := map[string]bool{"< 1 s": waited < time.Second, "1 to 8 s": waited >= time.Second && waited < lookTime, "8 s or more": waited == lookTime}
			if !within[r.waits[i]] {
				t.Errorf("%s: waited %v, recorded %s", name, waited, r.waits[i])
			}
		}
	}
}

// A look ends with the answer it has when nobody waits for it any more.
func TestALookEndsWithItsConnection(t *testing.T) {
	transcripts := object(read(t, golden+"sessions/shell-read.json"))
	tried := 0
	for i, wait := range []string{"8 s or more"} {
		for _, name := range transcripts.Keys() {
			value, _ := transcripts.Member(name)
			r := recorded(t, object(value))
			if r.waits[0] != wait || len(r.calls) != 1 {
				continue
			}
			tried++
			s := r.open(t)
			s.engine.again = true
			close(s.gate.over)
			if _, err := s.Call(context.Background(), r.calls[0].Text("name"), arguments(r.calls[0])); err != nil || len(s.engine.asked) != 1 {
				t.Errorf("%d %s: asked %d times, %v", i, name, len(s.engine.asked), err)
			}
		}
	}
	if tried == 0 {
		t.Error("no recorded look lasts")
	}
}

func TestShellAccessThroughListAndCall(t *testing.T) {
	const name = "computer_shell_start"
	methods := []string{"computer.process.start", "computer.process.read", "computer.process.cancel", "computer.process.list", "computer.process.input"}
	for _, level := range []authority.Commands{authority.FullCommands, authority.WorkspaceCommands} {
		full := level == authority.FullCommands
		for _, path := range []string{".", "/tmp", "../outside", "link/../dest"} {
			fields := `"workspaceId":"work","relativeCwd":"` + path + `","command":"true","write":false`
			if full {
				fields = `"relativeCwd":"` + path + `","command":"true","access":"full"`
			}
			const execution = `"execution":{"ownerId":"owner","sessionId":"session","taskId":"task","taskEpoch":"1","participantId":"participant","turnId":"turn","generation":"1"},"callId":"<UUID_1>"`
			reply, err := document.Decode([]byte(`{"status":"ok","data":{` + execution + `,"operationId":"op","handle":"handle"}}`))
			if err != nil {
				t.Fatal(err)
			}
			s := openCommands(t, methods, []exchange{{method: methods[0], operationID: "op", body: "{" + fields + "," + execution + "}", reply: object(reply)}}, nil, level)
			var list struct {
				Tools []struct {
					Name, Description string
					Annotations       struct{ OpenWorldHint bool }
					InputSchema       struct {
						Required   []string
						Properties map[string]struct{ Const string }
					}
				}
			}
			if err := json.Unmarshal(s.List(), &list); err != nil {
				t.Fatal(err)
			}
			found, input := false, false
			for _, tool := range list.Tools {
				if tool.Name == "computer_shell_input" {
					input = true
				}
				if (tool.Name == name || tool.Name == "computer_shell_input") && tool.Annotations.OpenWorldHint != full {
					t.Fatal(level, tool.Name, tool.Annotations)
				}
				if tool.Name != name {
					continue
				}
				found = true
				schema := tool.InputSchema
				_, write := schema.Properties["write"]
				if write == full || slices.Contains(schema.Required, "workspaceId") == full || slices.Contains(schema.Required, "write") == full || slices.Contains(schema.Required, "access") != full || (schema.Properties["access"].Const == "full") != full || strings.Contains(tool.Description, "write=false") == full {
					t.Fatal("wrong contract", level)
				}
				if full {
					for _, word := range []string{"login shell", "login environment", "network", "writes anywhere", "12 hours"} {
						if !strings.Contains(tool.Description, word) {
							t.Fatal("missing", word)
						}
					}
				}
			}
			if !found || input != full {
				t.Fatal("missing command tool")
			}
			stale := []string{`"access":"full"`}
			if full {
				stale = []string{`"write":false`, `"write":true`, `"access":"full","write":false`, `"stdin":""`}
			}
			for _, different := range stale {
				raw, err := s.Call(t.Context(), name, []byte(`{"operationId":"op","workspaceId":"work","relativeCwd":".","command":"true",`+different+`}`))
				if err != nil || !strings.Contains(string(raw), "PROCESS_ACCESS_MISMATCH") || !strings.Contains(string(raw), "Refresh the tools") || len(s.engine.asked) != 0 || s.gate.last.Effect {
					t.Fatal("stale request reached admission", err, string(raw))
				}
			}
			invalid := []string{`{"operationId":"op","command":"true","relativeCwd":".","write":false}`}
			if full {
				invalid = nil
				for _, bad := range []string{"", `a\u0000`, `\ud800`, strings.Repeat("é", 2049)} {
					invalid = append(invalid, `{"operationId":"op","command":"true","relativeCwd":"`+bad+`","access":"full"}`)
				}
			}
			for _, request := range invalid {
				raw, err := s.Call(t.Context(), name, []byte(request))
				if err != nil || !strings.Contains(string(raw), `"isError":true`) || len(s.engine.asked) != 0 {
					t.Fatal("invalid cwd reached engine", err)
				}
			}
			raw, err := s.Call(t.Context(), name, []byte(`{"operationId":"op",`+fields+`}`))
			allowed := full || path == "."
			if err != nil || strings.Contains(string(raw), `"status":"ok"`) != allowed || (len(s.engine.asked) == 1) != allowed {
				t.Fatal(level, path, err, string(raw))
			}
			if full {
				raw, err = s.Call(t.Context(), name, []byte(`{"operationId":"op",`+fields+`}`))
				if err != nil || !strings.Contains(string(raw), "PROCESS_OUTCOME_UNKNOWN") || len(s.engine.asked) != 1 {
					t.Fatal("duplicate start", string(raw), err)
				}
			}
		}
	}
}

func TestFullJobTools(t *testing.T) {
	methods := []string{"computer.process.start", "computer.process.read", "computer.process.cancel", "computer.process.list", "computer.process.input"}
	const execution = `"execution":{"ownerId":"owner","sessionId":"session","taskId":"task","taskEpoch":"1","participantId":"participant","turnId":"turn","generation":"1"},"callId":"<UUID_1>"`
	const target = `"operationId":"op","handle":"h"`
	const part = target + `,"sequence":0,"text":"abc","close":true`
	for _, tc := range []struct{ name, method, id, args, body, reply, want string }{
		{"computer_shell_list", methods[3], "", "{}", "{" + execution + "}", `"jobs":[{` + target + `,"state":"running","startedAt":"100"}],"more":false`, `"state":"running"`},
		{"computer_shell_input", methods[4], "send", "{" + part + `,"inputOperationId":"send"}`, "{" + part + "," + execution + "}", target + `,"inputOperationId":"send","nextSequence":1,"closed":true`, `"nextSequence":1`},
	} {
		reply, err := document.Decode([]byte(`{"status":"ok","data":{` + execution + "," + tc.reply + "}}"))
		if err != nil {
			t.Fatal(err)
		}
		s := openCommands(t, methods, []exchange{{method: tc.method, operationID: tc.id, body: tc.body, reply: object(reply)}}, nil, authority.FullCommands)
		raw, err := s.Call(t.Context(), tc.name, []byte(tc.args))
		if err != nil || !strings.Contains(string(raw), tc.want) || len(s.engine.asked) != 1 {
			t.Fatal(tc.name, string(raw), err)
		}
		if tc.id != "" {
			raw, err = s.Call(t.Context(), tc.name, []byte(tc.args))
			if err != nil || !strings.Contains(string(raw), "PROCESS_OUTCOME_UNKNOWN") || len(s.engine.asked) != 1 {
				t.Fatal("duplicate input", string(raw), err)
			}
		}
		restricted := openCommands(t, methods, nil, nil, authority.WorkspaceCommands)
		if strings.Contains(string(restricted.List()), tc.name) {
			t.Fatal("exposed to Workspace", tc.name)
		}
	}
}

func TestFullCancelLostResponseIsNeverResent(t *testing.T) {
	methods := []string{"computer.process.start", "computer.process.read", "computer.process.cancel", "computer.process.list", "computer.process.input"}
	s := openCommands(t, methods, []exchange{{err: context.DeadlineExceeded}}, nil, authority.FullCommands)
	s.engine.anything = true
	for i, id := range []string{"cancel", "cancel", "another"} {
		raw, err := s.Call(t.Context(), "computer_shell_cancel", []byte(`{"operationId":"op","handle":"h","cancelOperationId":"`+id+`"}`))
		if err != nil || len(s.engine.asked) != 1 || !strings.Contains(string(raw), `"status":"unknown"`) || i > 0 && !strings.Contains(string(raw), "PROCESS_OUTCOME_UNKNOWN") {
			t.Fatal(id, string(raw), err, s.engine.asked)
		}
	}
}
