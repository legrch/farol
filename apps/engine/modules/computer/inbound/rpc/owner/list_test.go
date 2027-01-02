package owner

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
)

func TestListMapsOnlyAvailableFields(t *testing.T) {
	c := &commands{rows: []process.OwnedCommand{{
		OperationID: "a",
		Text:        "pwd",
		Folder:      "/here",
		StartedAt:   123,
		State:       process.OwnedRunning,
		CanStop:     true,
	}, {
		OperationID: "b",
		StartedAt:   124,
		State:       process.OwnedUnknown,
	}}}
	result, err := serve(c).List(t.Context(), &computerv1.OwnedCommandsRequest{})
	if err != nil || result.More || len(result.Commands) != 2 {
		t.Fatal(result, err)
	}
	a, b := result.Commands[0], result.Commands[1]
	if a.CommandId != "a" || a.GetText() != "pwd" || a.GetFolder() != "/here" || a.StartedAt != "123" || a.State != "running" || !a.CanStop || b.Text != nil || b.Folder != nil || b.State != "unknown" || b.CanStop {
		t.Fatal(result)
	}
}
