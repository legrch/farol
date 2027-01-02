package registry

import (
	"context"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// A request is sent once, whatever becomes of it, and only what was proven not
// to be sent is a refusal.
func TestNothingIsSentAgain(t *testing.T) {
	write := `{"operationId":"write-1","workspaceId":"workspace","relativePath":"a.ts","content":"x","expectedSha256":null}`
	start := `{"operationId":"write-1","workspaceId":"workspace","relativeCwd":".","command":"true","write":false}`
	task := `{"operationId":"00000000-0000-4000-8000-000000000003","projectId":"project","expectedRevision":"` + strings.Repeat("a", 40) + `","message":"m"}`
	r := recorded(t, object(read(t, golden+"sessions/tools-success.json")))
	for _, test := range []struct {
		kind  failure.Kind
		code  string
		write string
		start string
		tasks string
	}{
		{failure.Unavailable, "connector_unavailable", "refused", "refused", "refused"},
		{failure.Unavailable, "backpressure", "refused", "refused", "refused"},
		{failure.Refused, "connector_member_left", "refused", "refused", "refused"},
		{failure.Refused, "invalid_request", "refused", "refused", "refused"},
		{failure.Refused, "connector_call_cancelled", "refused", "refused", "refused"},
		{failure.Refused, "duplicate_operation_id", "unknown", "unknown", "unknown"},
		{failure.Unknown, "connector_transport_ended", "unknown", "unknown", "unknown"},
		{failure.Unknown, "connector_protocol_violation", "unknown", "unknown", "unknown"},
	} {
		for tool, call := range map[string][2]string{
			"computer_workspace_write": {write, test.write},
			"computer_shell_start":     {start, test.start},
			"coding_task_create":       {task, test.tasks},
		} {
			s := open(t, r.capabilities, []exchange{{err: failure.New(test.kind, test.code)}})
			s.engine.anything = true
			raw, err := s.Call(context.Background(), capabilityport.CallParams{
				Name:      tool,
				Arguments: []byte(call[0]),
			})
			if err != nil || !strings.Contains(string(raw), `"status":"`+call[1]+`"`) || len(s.engine.asked) != 1 {
				t.Errorf("%s %s: %s %v", tool, test.code, raw, err)
			}
			// The first one may be running: nothing tells the caller to repeat it
			// under another operation ID.
			if test.code == "duplicate_operation_id" && strings.Contains(string(raw), "needs a new operationId") {
				t.Errorf("%s advises a repeat: %s", tool, raw)
			}
		}
	}
}

func TestWithheldCommandsOnBothDiscoveryAnswers(t *testing.T) {
	r := recorded(t, object(read(t, golden+"sessions/tools-success.json")))
	reason := "executable_integrity"
	// The engine leaves such a connection without commands.
	s := openCommands(t, []string{"computer.connector.verification"}, r.exchanges, &reason, authority.NoCommands)
	for _, tool := range []string{"computer_connection_status", "computer_workspace_catalogue"} {
		raw, err := s.Call(t.Context(), capabilityport.CallParams{
			Name:      tool,
			Arguments: nil,
		})
		if err != nil {
			t.Fatal(err)
		}
		answer, err := document.Decode(raw)
		if err != nil || object(answer).Text("structuredContent.message") != "Commands are on but unavailable right now because Farol could not verify the system or the files it needs to run commands." {
			t.Fatalf("%s: %s %v", tool, raw, err)
		}
		if tool == "computer_connection_status" && object(answer).Text("structuredContent.data.capabilities.commands") != "unavailable" {
			t.Fatalf("the mode: %s", raw)
		}
	}
	if len(s.engine.asked) != 2 {
		t.Fatal(s.engine.asked)
	}
}
