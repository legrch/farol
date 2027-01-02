package handoff

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"

	ownersvc "github.com/legrch/farol/apps/engine/modules/task/app/services/owner"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// The answer is the example the desktop reads in its own test.
func TestOwnerListAnswersTheSharedExample(t *testing.T) {
	owned := &ownerScript{}
	owned.rows = []ownersvc.Row{
		{
			TaskID:     "t-000000000000000000000001",
			DispatchID: "dispatch-1",
			Lifecycle:  task.Running,
			Folder:     "/fixture/project",
			StartedAt:  millis("2026-12-24T01:00:00Z"),
			SeenAt:     millis("2026-12-24T01:05:00Z"),
			Reported:   task.Completed,
		},
		{TaskID: "t-000000000000000000000002", Lifecycle: task.Unknown, Pending: task.Create, Folder: "/fixture/other"},
	}
	raw, err := os.ReadFile("../../../../../../../tests/fixtures/desktop/task-handoff.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture map[string]any
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	var got any
	out := callOwner(t, owned, "task.owner.list", "", struct{}{})
	if out.Status != "ok" || json.Unmarshal(out.Data, &got) != nil || !reflect.DeepEqual(got, fixture["TaskHandoffOwnedList"]) {
		t.Fatal(out.Status, out.Code, string(out.Data))
	}
	owned.rows, owned.err = nil, domain.ErrUnknown
	if out := callOwner(t, owned, "task.owner.list", "", struct{}{}); out.Status != "unknown" || len(out.Data) != 0 {
		t.Fatal(out)
	}
}

// A time and a turn that are not known are left out, and no row is no null.
func TestAnInventoryNamesOnlyWhatIsKnown(t *testing.T) {
	owned := &ownerScript{}
	answers(t, callOwner(t, owned, "task.owner.list", "", struct{}{}), "ok", `{"rows":[]}`)
	owned.rows = []ownersvc.Row{
		{
			TaskID:          id24,
			DispatchID:      "dispatch",
			Lifecycle:       task.Running,
			Pending:         task.Message,
			CancelRequested: true,
			Folder:          "/fixture/\xffproject",
			StartedAt:       millis("2026-12-24T01:00:00Z") + 7,
			SeenAt:          millis("2026-12-24T01:05:00Z"),
			Reported:        task.Failed,
			CanStop:         true,
		},
		{TaskID: id24, Lifecycle: task.Unknown, Folder: "/f"},
	}
	answers(t, callOwner(t, owned, "task.owner.list", "", struct{}{}), "ok",
		`{"rows":[{"taskId":"`+id24+`","dispatchId":"dispatch","lifecycle":"running","pending":"message","reportedLifecycle":"failed","cancelRequested":true,`+
			`"folder":"/fixture/�project","startedAt":"2026-12-24T01:00:00.007Z","seenAt":"2026-12-24T01:05:00.000Z","canStop":true},`+
			`{"taskId":"`+id24+`","lifecycle":"outcome_unknown","cancelRequested":false,"folder":"/f","canStop":false}]}`)
}
