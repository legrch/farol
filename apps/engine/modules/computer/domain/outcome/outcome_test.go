package outcome

import (
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/catalogue"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

func decoded(t *testing.T, text string) *document.Object {
	t.Helper()
	value, err := document.Decode([]byte(text))
	if err != nil {
		t.Fatal(text, err)
	}
	return value.(*document.Object)
}

func TestExplain(t *testing.T) {
	const page = `{"status":"ok","data":{"text":"x","page":{"offset":"4","size":"9","nextOffset":"5"}}}`
	for name, test := range map[string]struct {
		tool   string
		answer string
		want   string
	}{
		"said":           {"computer_workspace_read", `{"status":"ok","message":"m","data":{}}`, "m"},
		"whole":          {"computer_workspace_read", `{"status":"ok","data":{"text":"x","page":{"offset":"0","size":"1"}}}`, ""},
		"piece":          {"computer_workspace_read", page, "Partial: bytes 4 to 5 of 9. Read on with offset 5."},
		"past the end":   {"computer_workspace_read", `{"status":"ok","data":{"text":"","page":{"offset":"4","size":"4"}}}`, "Nothing at this offset: the file has 4 bytes."},
		"one left out":   {"computer_workspace_list", `{"status":"ok","data":{"truncated":false,"unshown":{"links":1}}}`, "1 link is not shown."},
		"some left out":  {"computer_workspace_list", `{"status":"ok","data":{"unshown":{"links":1,"special":2,"unnamed":1}}}`, "1 link, 2 special files and 1 entry with a name Farol does not take are not shown."},
		"already ended":  {"computer_shell_cancel", `{"status":"ok","data":{"status":"already_terminal"}}`, "The command had already ended, so nothing was cancelled: read its result with computer_shell_read."},
		"more tasks":     {"coding_task_list", `{"status":"ok","data":{"rows":[],"next":"n"}}`, "Partial: more tasks follow: pass next as cursor."},
		"no project":     {"coding_project_list", `{"status":"ok","data":{"projects":[],"reason":"TASK_CAPABILITY_UNAVAILABLE"}}`, "No coding project is available for a new agent now, so do not call this again to wait for one. If an agent you started earlier has no known outcome, read it with coding_task_operation_read and do not repeat its work. Otherwise do the work with the file and command tools."},
		"a project":      {"coding_project_list", `{"status":"ok","data":{"projects":[{"projectId":"p"}]}}`, ""},
		"stored state":   {"coding_task_status", `{"status":"ok","data":{"result":{"observed":false}}}`, "This is the state Farol stored last, not one seen just now."},
		"unknown, asked": {"coding_task_operation_read", `{"status":"ok","data":{"receipt":{"state":"outcome_unknown"}}}`, "What became of this request is not known: do not send it again. The owner can look in the provider's own app."},
	} {
		before := decoded(t, test.answer)
		if got := Explain(test.tool, catalogue.Read, before, false, false).Text("message"); got != test.want {
			t.Errorf("%s: %q", name, got)
		}
	}
	lost := Explain("computer_workspace_write", catalogue.Change, decoded(t, `{"status":"unknown","code":"X"}`), false, false)
	if lost.Text("message") != maybe[catalogue.Change] || lost.Text("code") != "X" {
		t.Errorf("%s", document.Compact(lost))
	}
}

// The catalogue knows no operation history, so after a create whose outcome is
// unknown an empty one must not say that nothing was started.
func TestExplainAnEmptyCatalogueAfterAnUnknownCreate(t *testing.T) {
	Explain("coding_task_create", catalogue.Change, decoded(t, `{"status":"unknown","code":"TASK_OUTCOME_UNKNOWN"}`), false, false)
	got := Explain("coding_project_list", catalogue.Read, decoded(t, `{"status":"ok","data":{"projects":[],"reason":"TASK_CAPABILITY_UNAVAILABLE"}}`), false, false).Text("message")
	if !strings.Contains(got, "read it with coding_task_operation_read and do not repeat its work") || strings.Contains(got, "Nothing was started") {
		t.Error(got)
	}
}

func TestWithoutEcho(t *testing.T) {
	answer := decoded(t, `{"status":"ok","data":{"callId":"c","execution":{},"text":"x","origin":{},"handle":"h"}}`)
	if got := string(document.Compact(WithoutEcho(answer))); got != `{"status":"ok","data":{"text":"x","handle":"h"}}` {
		t.Error(got)
	}
	plain := decoded(t, `{"status":"unknown"}`)
	if WithoutEcho(plain) != plain {
		t.Error("an answer without data changed")
	}
}

func TestReadOnly(t *testing.T) {
	if got := ReadOnly("Mine", true, true); !strings.HasPrefix(got, "This call removed nothing. "+before[catalogue.Change]+" Workspace Mine is Read only.") {
		t.Error(got)
	}
	if got := ReadOnly("Mine", false, false); !strings.HasPrefix(got, "This call wrote nothing. Workspace Mine is Read only.") {
		t.Error(got)
	}
}

func TestCommandsUnavailableKeepsNativeTextPrivate(t *testing.T) {
	for _, reason := range []string{"admission_policy", "confinement_policy", "directory_policy", "filesystem_policy", "runtime_integrity", "executable_integrity", "/private/path"} {
		said := CommandsUnavailable(reason)
		if !strings.HasPrefix(said, "Commands are on but unavailable right now because ") || strings.Contains(said, reason) || strings.Count(said, ".") != 1 {
			t.Error(said)
		}
	}
}
