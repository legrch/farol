package response

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

func TestThread(t *testing.T) {
	selection := decoded(t, `{"reference":{"threadId":"a","turnId":"b"}}`)
	at := func(body, data string) Verdict {
		return Thread(call(t, "", body), ok(t, data), selection, "A", every)
	}
	const same = `"selection":{"reference":{"turnId":"b","threadId":"a"}}`
	const bad = "unknown selected_codex_read_response_crossed"
	verdicts(t, cases{
		"running":            {at(`{}`, `{`+same+`,"lifecycle":"running","text":"","resultEvidence":""}`), "ok"},
		"completed":          {at(`{"includeResult":true}`, `{`+same+`,"lifecycle":"completed","text":"x","resultEvidence":"provider_history"}`), "ok"},
		"a text not asked":   {at(`{}`, `{`+same+`,"lifecycle":"completed","text":"x","resultEvidence":"provider_history"}`), bad},
		"no evidence":        {at(`{}`, `{`+same+`,"lifecycle":"completed","text":"","resultEvidence":""}`), bad},
		"a text too early":   {at(`{"includeResult":true}`, `{`+same+`,"lifecycle":"running","text":"x","resultEvidence":""}`), bad},
		"retained":           {at(`{}`, `{`+same+`,"lifecycle":"running","retained":true}`), bad},
		"another turn":       {at(`{}`, `{"selection":{"reference":{"turnId":"c","threadId":"a"}},"lifecycle":"running"}`), bad},
		"refused":            {Thread(Call{}, Reply{Status: "refused", Code: "TASK_UNAVAILABLE"}, selection, "A", every), "refused TASK_UNAVAILABLE"},
		"refused, code kept": {Thread(Call{}, Reply{Status: "refused", Code: "SECRET"}, selection, "A", every), "refused selected_codex_read_unavailable"},
		"no data":            {Thread(Call{}, Reply{Status: "ok"}, selection, "A", every), "unknown selected_codex_read_response_invalid"},
	})
}

func TestSelection(t *testing.T) {
	if Selection(nil) != nil {
		t.Error("a selection of nothing")
	}
	root := connector.CodexRoot{Path: "/p", Device: "1", Inode: "2", GitCommonDirectory: "/g"}
	got := string(document.Compact(Selection(&connector.CodexRead{ThreadID: "a", TurnID: "b", Binding: connector.CodexBinding{
		Provider: "codex", ProfileID: "p", HostID: "h", ProjectID: "j", WorkspaceID: "w", Project: root, Writer: root, ModelAlias: "m", Model: "n", Effort: "e", ConfigDigest: "d"}})))
	const place = `{"path":"/p","device":"1","inode":"2","gitCommonDirectory":"/g"}`
	want := `{"binding":{"provider":"codex","profileId":"p","hostId":"h","projectId":"j","workspaceId":"w","project":` + place + `,"writer":` + place +
		`,"modelAlias":"m","model":"n","effort":"e","configDigest":"d"},"reference":{"threadId":"a","turnId":"b"}}`
	if got != want {
		t.Error(got)
	}
}
