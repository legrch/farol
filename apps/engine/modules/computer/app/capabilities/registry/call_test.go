package registry

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/catalogue"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/outcome"
)

// The transcripts of one call after another, with every byte of every request
// and of every result.
func TestTranscripts(t *testing.T) {
	for _, name := range []string{"validation", "tools-success", "engine-refusal", "engine-unavailable", "read-only", "resent", "task-receipts"} {
		t.Run(name, func(t *testing.T) {
			transcript := object(read(t, golden+"sessions/"+name+".json"))
			cases := map[string]*document.Object{"": transcript}
			if transcript.At("socket") == nil && len(transcript.List("socket")) == 0 {
				cases = map[string]*document.Object{}
				for _, key := range transcript.Keys() {
					value, _ := transcript.Member(key)
					cases[key] = object(value)
				}
			}
			for key, transcript := range cases {
				r := recorded(t, transcript)
				if len(r.calls) == 0 {
					t.Fatal("no call in", key)
				}
				s := r.open(t)
				for i, params := range r.calls {
					s.call(t, params.Text("name"), arguments(params), r.results[i])
				}
				if left := len(s.engine.exchanges); left != 0 {
					t.Errorf("%s: %d recorded requests were not sent", key, left)
				}
			}
		})
	}
}

func TestCallsThatReachNoTool(t *testing.T) {
	s := open(t, nil, nil)
	for name, test := range map[string]struct {
		tool, arguments string
		want            error
	}{
		"unknown":    {"golden_unknown", "{}", capability.ErrUnknownTool},
		"array":      {"computer_workspace_list", "[]", capability.ErrArguments},
		"null":       {"computer_workspace_list", "null", capability.ErrArguments},
		"no JSON":    {"computer_workspace_list", "{", capability.ErrArguments},
		"two values": {"computer_workspace_list", "{}{}", capability.ErrArguments},
	} {
		if out, err := s.Call(context.Background(), test.tool, []byte(test.arguments)); !errors.Is(err, test.want) || out != nil {
			t.Errorf("%s: %s %v", name, out, err)
		}
	}
}

// A tool that the connection cannot serve says why and what the owner can do,
// without a request to the engine or an entry in the log.
func TestToolsThatAreNotOffered(t *testing.T) {
	const (
		ask      = " Do not work around it: ask the owner, who sets Commands in Setup → Workspaces."
		off      = "Nothing was done. Commands are off." + ask
		fullOnly = "Nothing was done. This works only where Commands are set to Full access." + ask
		broken   = "Nothing was done. Commands are on, but Farol cannot run them now: ask the owner to look at Setup → Workspaces."
		tasks    = "Nothing was done. Coding tasks need Commands set to Full access." + ask
		other    = "Nothing was done. This connection does not offer this now: tell the owner."
	)
	const target = `"operationId":"op","handle":"h"`
	const write = `{"operationId":"write-1","workspaceId":"workspace","relativePath":"a.ts","content":"x","expectedSha256":null}`
	create := `{"operationId":"00000000-0000-4000-8000-000000000003","projectId":"project","expectedRevision":"` + strings.Repeat("a", 40) + `","message":"m"}`
	for name, test := range map[string]struct {
		level                 authority.Commands
		tool, arguments, want string
	}{
		"read, off":            {authority.NoCommands, "computer_shell_read", "{" + target + "}", off},
		"cancel, off":          {authority.NoCommands, "computer_shell_cancel", "{" + target + `,"cancelOperationId":"c"}`, off},
		"list, off":            {authority.NoCommands, "computer_shell_list", "{}", off},
		"input, verification":  {authority.VerificationCommands, "computer_shell_input", "{" + target + `,"inputOperationId":"i","sequence":0,"text":"","close":true}`, off},
		"list, workspace only": {authority.WorkspaceCommands, "computer_shell_list", "{}", fullOnly},
		"read, unavailable":    {authority.WorkspaceCommands, "computer_shell_read", "{" + target + "}", broken},
		"task, workspace only": {authority.WorkspaceCommands, "coding_task_create", create, tasks},
		"task, full":           {authority.FullCommands, "coding_task_create", create, other},
		"change":               {authority.FullCommands, "computer_workspace_write", write, other},
	} {
		s := openCommands(t, nil, nil, nil, test.level)
		raw, err := s.Call(context.Background(), test.tool, []byte(test.arguments))
		if err != nil {
			t.Fatal(name, err)
		}
		decoded, err := document.Decode(raw)
		answer := object(decoded).At("structuredContent")
		if err != nil || answer.Text("status") != "refused" || answer.Text("code") != "connector_method_unsupported" || answer.Text("message") != test.want {
			t.Errorf("%s: %s %v", name, raw, err)
		}
		if len(s.engine.asked) != 0 || len(s.log.begun) != 0 {
			t.Errorf("%s: asked %v, logged %v", name, s.engine.asked, s.log.begun)
		}
	}
}

// A start while Commands are off keeps its own answer, served or not.
func TestAStartWhileCommandsAreOff(t *testing.T) {
	s := openCommands(t, nil, nil, nil, authority.NoCommands)
	raw, err := s.Call(context.Background(), "computer_shell_start", []byte(`{"operationId":"op","relativeCwd":".","command":"true"}`))
	if err != nil || !strings.Contains(string(raw), `"code":"AUTHORITY_COMMAND_DENIED"`) || !strings.Contains(string(raw), outcome.StartsOff) || len(s.engine.asked) != 0 {
		t.Errorf("%s %v", raw, err)
	}
}

// The arguments are checked before the tool is found not offered.
func TestWrongArgumentsOfAToolThatIsNotOffered(t *testing.T) {
	s := open(t, nil, nil)
	raw, err := s.Call(context.Background(), "computer_workspace_write", []byte(`{"golden":1}`))
	if err != nil || !strings.Contains(string(raw), "Input validation error") {
		t.Errorf("%s %v", raw, err)
	}
}

func TestIncludeResultWithoutItsMethod(t *testing.T) {
	success := recorded(t, object(read(t, golden+"sessions/tools-success.json")))
	methods := slices.DeleteFunc(slices.Clone(success.capabilities), func(name string) bool {
		return name == catalogue.TaskResult || strings.HasPrefix(name, "task.handoff.") && slices.Contains([]string{"create", "message", "continue", "stop"}, strings.TrimPrefix(name, "task.handoff."))
	})
	for _, next := range success.exchanges {
		if next.method != "task.handoff.status" {
			continue
		}
		s := open(t, methods, []exchange{next})
		raw, err := s.Call(context.Background(), "coding_task_status", document.Compact(document.New(pair("taskId", next.reply.Text("data.row.taskId")), pair("includeEvidence", true), pair("includeResult", true))))
		if err != nil || !strings.Contains(string(raw), `"resultUnavailable":{"status":"refused","code":"connector_method_unsupported"}`) || len(s.engine.asked) != 1 {
			t.Error(string(raw), s.engine.asked, err)
		}
		return
	}
	t.Fatal("no recorded status")
}
