package registry

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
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
		tool      string
		arguments string
		want      error
	}{
		"unknown":    {"golden_unknown", "{}", capabilityport.ErrUnknownTool},
		"array":      {"computer_workspace_list", "[]", capabilityport.ErrArguments},
		"null":       {"computer_workspace_list", "null", capabilityport.ErrArguments},
		"no JSON":    {"computer_workspace_list", "{", capabilityport.ErrArguments},
		"two values": {"computer_workspace_list", "{}{}", capabilityport.ErrArguments},
	} {
		if out, err := s.Call(context.Background(), capabilityport.CallParams{
			Name:      test.tool,
			Arguments: []byte(test.arguments),
		}); !errors.Is(err, test.want) || out != nil {
			t.Errorf("%s: %s %v", name, out, err)
		}
	}
}

// A tool that the connection cannot serve says why and what the owner can do,
// without a request to the engine or an entry in the log.
func TestToolsThatAreNotOffered(t *testing.T) {
	const (
		ask      = " Do not work around it: ask the owner, who sets Commands in Setup → Workspaces."
		off      = "Commands are off." + ask
		broken   = "Commands are on, but Farol cannot run them now: ask the owner to look at Setup → Workspaces."
		withheld = "Commands are on but unavailable right now because Farol could not verify the system or the files it needs to run commands. Tell the owner."
		tasks    = "Farol was started without coding tasks, and changing Commands does not turn them on: tell the owner."
		other    = "This connection does not offer this now: tell the owner."
		command  = "This says nothing about what the command did. Nothing was read. "
		again    = " Do not start that command again, with this operationId or a new one."
	)
	const target = `"operationId":"op","handle":"h"`
	const file = `"operationId":"write-1","workspaceId":"workspace","relativePath":"a.ts"`
	create := `{"operationId":"00000000-0000-4000-8000-000000000003","projectId":"project","expectedRevision":"` + strings.Repeat("a", 40) + `","message":"m"}`
	reason := "executable_integrity"
	for name, test := range map[string]struct {
		level     authority.Commands
		refusal   *string
		tool      string
		arguments string
		want      string
	}{
		"read, off":            {authority.NoCommands, nil, "computer_shell_read", "{" + target + "}", command + off + again},
		"cancel, off":          {authority.NoCommands, nil, "computer_shell_cancel", "{" + target + `,"cancelOperationId":"c"}`, "Nothing was done. " + off},
		"list, off":            {authority.NoCommands, nil, "computer_shell_list", "{}", "Nothing was read. " + off},
		"input, verification":  {authority.VerificationCommands, nil, "computer_shell_input", "{" + target + `,"inputOperationId":"i","sequence":0,"text":"","close":true}`, "Nothing was done. " + off},
		"list, workspace only": {authority.WorkspaceCommands, nil, "computer_shell_list", "{}", "Nothing was read. This works only where Commands are set to Full access." + ask},
		"read, unavailable":    {authority.WorkspaceCommands, nil, "computer_shell_read", "{" + target + "}", command + broken + again},
		"read, withheld":       {authority.NoCommands, &reason, "computer_shell_read", "{" + target + "}", command + withheld + again},
		"list, withheld":       {authority.NoCommands, &reason, "computer_shell_list", "{}", "Nothing was read. " + withheld},
		"task, workspace only": {authority.WorkspaceCommands, nil, "coding_task_create", create, "Nothing was done. " + tasks},
		"task, full":           {authority.FullCommands, nil, "coding_task_create", create, "Nothing was done. " + tasks},
		"task look back": {authority.FullCommands, nil, "coding_task_operation_read", `{"operationId":"op"}`,
			"This says nothing about what became of that request. Nothing was read. " + tasks + " Do not send that request again under a new operationId."},
		"change": {authority.FullCommands, nil, "computer_workspace_write", "{" + file + `,"content":"x","expectedSha256":null}`, "Nothing was done. " + other},
		"change look back": {authority.FullCommands, nil, "computer_mutation_read", "{" + file + "}",
			"This says nothing about whether that change was made. Nothing was read. " + other + " Do not send that change again: read the file and compare."},
	} {
		s := openCommands(t, nil, nil, test.refusal, test.level)
		raw, err := s.Call(context.Background(), capabilityport.CallParams{
			Name:      test.tool,
			Arguments: []byte(test.arguments),
		})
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
	reason := "executable_integrity"
	for want, refusal := range map[string]*string{
		outcome.StartsOff: nil,
		"Nothing started. Commands are on but unavailable right now because ": &reason,
	} {
		s := openCommands(t, nil, nil, refusal, authority.NoCommands)
		raw, err := s.Call(context.Background(), capabilityport.CallParams{
			Name:      "computer_shell_start",
			Arguments: []byte(`{"operationId":"op","relativeCwd":".","command":"true"}`),
		})
		if err != nil || !strings.Contains(string(raw), `"code":"AUTHORITY_COMMAND_DENIED"`) || !strings.Contains(string(raw), want) || len(s.engine.asked) != 0 {
			t.Errorf("%s %v", raw, err)
		}
	}
}

// The arguments are checked before the tool is found not offered.
func TestWrongArgumentsOfAToolThatIsNotOffered(t *testing.T) {
	s := open(t, nil, nil)
	raw, err := s.Call(context.Background(), capabilityport.CallParams{
		Name:      "computer_workspace_write",
		Arguments: []byte(`{"golden":1}`),
	})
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
		raw, err := s.Call(context.Background(), capabilityport.CallParams{
			Name:      "coding_task_status",
			Arguments: document.Compact(document.New(pair("taskId", next.reply.Text("data.row.taskId")), pair("includeEvidence", true), pair("includeResult", true))),
		})
		if err != nil || !strings.Contains(string(raw), `"resultUnavailable":{"status":"refused","code":"connector_method_unsupported"}`) || len(s.engine.asked) != 1 {
			t.Error(string(raw), s.engine.asked, err)
		}
		return
	}
	t.Fatal("no recorded status")
}
