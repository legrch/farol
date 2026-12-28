package selftest

import (
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/pkg/envelope"
)

func TestMarkerHistoryListsEachSelectionWithItsPhase(t *testing.T) {
	r := &rig{markers: []repo.SelfTestMarkerHistoryEntry{{Binding: listedBinding(testOperation, 4), Phase: state.SelfTestMarkerSelected}}}
	got := r.call(t, "computer.selftest.marker.history", envelope.Request{Body: historyBody(t, "work")})
	if got != `ok  {"workspaceId":"work","entries":[{"selection":{"operationId":"00000000-0000-4000-8000-000000000001","workspaceId":"work","computerGeneration":"3","planVersion":"4"},"phase":"selected"}]}` {
		t.Fatal("marker history", got)
	}
	if !slices.Equal(r.calls, []string{"slot", "markers"}) {
		t.Fatal("calls", r.calls)
	}
	// An empty list is written.
	if got := (&rig{}).call(t, "computer.selftest.marker.history", envelope.Request{Body: historyBody(t, "work")}); got != `ok  {"workspaceId":"work","entries":[]}` {
		t.Fatal(got)
	}
}
