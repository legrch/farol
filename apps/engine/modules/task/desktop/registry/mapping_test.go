package registry

import (
	"encoding/json"
	"strings"
	"testing"

	owner "github.com/legrch/farol/apps/engine/modules/task/app/services/registry"
	"github.com/legrch/farol/apps/engine/modules/task/domain/registry"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

func repeat(value string, count int) string { return strings.Repeat(value, count) }

func TestAHalfSurrogateLeavesAsAReplacementAndNothingAbsentIsSent(t *testing.T) {
	out, err := state(owner.State{Revision: 1, Tasks: []owner.Task{{Live: registry.Live{
		ID: "t", SessionID: "t", TurnID: "u", Label: "cut \xed\xa0\xbd", Lifecycle: registry.Idle,
		Agent:   registry.AgentSummary{Presence: registry.Cleared},
		Context: registry.ContextSummary{Presence: registry.Cleared},
	}}}})
	if err != nil {
		t.Fatal(err)
	}
	var got wire.TaskRegistryState
	if err := json.Unmarshal(out.Data, &got); err != nil {
		t.Fatal(err)
	}
	if got.Tasks[0].Label != "cut \uFFFD" || strings.Contains(string(out.Data), "agent") ||
		strings.Contains(string(out.Data), "context") || strings.Contains(string(out.Data), "requestedModel") {
		t.Fatal(string(out.Data))
	}
}
