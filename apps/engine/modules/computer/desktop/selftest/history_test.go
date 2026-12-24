package selftest

import (
	"errors"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/transport/desktop"
)

func listedBinding(operation string, version uint8) state.SelfTestBinding {
	return state.SelfTestBinding{Identity: state.Identity{Scope: state.ScopeOwnerSettings, OperationID: operation, OwnerID: "owner", ProfileID: "profile", ComputerID: "computer"}, WorkspaceID: "work", ComputerGeneration: 3, Version: version}
}

func TestHistoriesListEachSelectionWithItsPhase(t *testing.T) {
	r := &rig{
		markers: []repo.SelfTestMarkerHistoryEntry{{Binding: listedBinding(testOperation, 4), Phase: state.SelfTestMarkerSelected}},
		history: []repo.SelfTestHistoryEntry{{Binding: listedBinding(testOperation, 2), Phase: state.Completed}},
	}
	got := r.call(t, "computer.selftest.marker.history", desktop.Request{Body: historyBody(t, "work")})
	if got != `ok  {"workspaceId":"work","entries":[{"selection":{"operationId":"00000000-0000-4000-8000-000000000001","workspaceId":"work","computerGeneration":"3","planVersion":"4"},"phase":"selected"}]}` {
		t.Fatal("marker history", got)
	}
	got = r.call(t, "computer.selftest.history", desktop.Request{Body: historyBody(t, "work")})
	if got != `ok  {"workspaceId":"work","entries":[{"selection":{"operationId":"00000000-0000-4000-8000-000000000001","workspaceId":"work","computerGeneration":"3","planVersion":"2"},"phase":"completed"}]}` {
		t.Fatal("history", got)
	}
	if !slices.Equal(r.calls, []string{"slot", "markers", "slot", "history"}) {
		t.Fatal("calls", r.calls)
	}
}

func TestHistoriesAreUnavailableWhenListingFailsOrLeavesTheSchema(t *testing.T) {
	for _, method := range []string{"computer.selftest.marker.history", "computer.selftest.history"} {
		r := &rig{listErr: errors.New("listing failed")}
		if got := r.call(t, method, desktop.Request{Body: historyBody(t, "work")}); got != "unavailable COMPUTER_AUTHORITY_STORE_UNAVAILABLE " {
			t.Fatal(method, got)
		}
		r = &rig{
			markers: []repo.SelfTestMarkerHistoryEntry{{Binding: listedBinding("", 4), Phase: state.SelfTestMarkerSelected}},
			history: []repo.SelfTestHistoryEntry{{Binding: listedBinding("", 4), Phase: state.Completed}},
		}
		if got := r.call(t, method, desktop.Request{Body: historyBody(t, "work")}); got != "unavailable COMPUTER_AUTHORITY_STORE_UNAVAILABLE " {
			t.Fatal(method, "entry outside the schema disclosed:", got)
		}
	}
}
