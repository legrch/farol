package route

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/services/route"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

func TestAnApprovalCarriesTheChoiceAndItsEnd(t *testing.T) {
	s := &served{owner: owner{outcome: route.Outcome{Status: route.Done}}}
	outcome, err := s.call(t, "task.codex.route.approve", "one", fmt.Sprintf(`{"workspaceId":%q,"projectId":%q,"sandbox":"read-only"}`, folder, project))
	want := fmt.Sprintf(`{"status":"done","projectId":%q,"projectRoot":"/project","expiresAtMillis":"1900000000123"}`, project)
	var got, expected any
	if json.Unmarshal([]byte(answered(t, outcome, err)), &got) != nil || json.Unmarshal([]byte(want), &expected) != nil || fmt.Sprint(got) != fmt.Sprint(expected) {
		t.Fatalf("%s", outcome.Data)
	}
	if len(s.asked) != 1 || s.asked[0] != (codex.Choice{WorkspaceID: folder, ProjectID: project, Sandbox: "read-only"}) {
		t.Fatalf("%+v", s.asked)
	}
}
