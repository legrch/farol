package task

import (
	"encoding/json"
	"reflect"
	"testing"

	readsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/read"

	"google.golang.org/protobuf/encoding/protojson"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/task"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// admitted is the facts of a body as a call hands them to a method.
func admitted(t *testing.T, body wire.ChatTaskFacts) *chatv1.TaskFacts {
	t.Helper()
	raw, err := json.Marshal(body)
	out := &chatv1.TaskFacts{}
	if err != nil || protojson.Unmarshal(raw, out) != nil {
		t.Fatal(string(raw), err)
	}
	return out
}

func TestTheFactsAreTakenAsSent(t *testing.T) {
	if got := facts(admitted(t, wire.ChatTaskFacts{BuildId: "b"})); got.Build != "b" || got.Settings != nil {
		t.Fatal(got)
	}
	verified := "w"
	got := facts(admitted(t, wire.ChatTaskFacts{
		BuildId: "b",
		Settings: &wire.ChatTaskSettings{
			ReviewRequired:      true,
			ComputerGeneration:  "3",
			VerifiedWorkspaceId: &verified,
			Workspaces:          []wire.ChatTaskWorkspace{{WorkspaceId: "w", Identified: true}},
		},
	})).Settings
	if !got.ReviewRequired || got.Account != "" || got.Generation != "3" || got.Verified != "w" ||
		len(got.Workspaces) != 1 || got.Workspaces[0] != (task.Workspace{
		ID:         "w",
		Identified: true,
	}) {
		t.Fatal(got)
	}
}

func TestReadCommandsUseTheSameFacts(t *testing.T) {
	in := admitted(t, wire.ChatTaskFacts{
		BuildId: "b",
		Settings: &wire.ChatTaskSettings{
			ComputerGeneration: "3",
			ReviewRequired:     true,
		},
	})
	prepare := readsvc.PreparePreviewCommand{ID: "prepare"}
	submit := readsvc.SubmitPreviewCommand{ID: "submit"}
	PrepareRead(in, &prepare)
	SubmitRead(in, &submit)
	if prepare.ID != "prepare" || submit.ID != "submit" || !reflect.DeepEqual(prepare.Facts, facts(in)) || !reflect.DeepEqual(submit.Facts, facts(in)) {
		t.Fatal(prepare, submit)
	}
}
