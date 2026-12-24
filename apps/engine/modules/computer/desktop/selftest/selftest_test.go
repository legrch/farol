package selftest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	selftestsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/selftest"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/transport/desktop"
)

const testOperation = "00000000-0000-4000-8000-000000000001"

var testPublication = wire.ComputerAuthorityPublication{Fence: "1", StoreRevision: "4", SettingsRevision: "8", Generation: "3", ApprovalDigest: strings.Repeat("a", 64), PublishOperationId: "publication"}

// rig is one adapter over a recording slot. Each operation answers from its
// field and records its name in calls.
type rig struct {
	calls      []string
	slotErr    error
	markers    []repo.SelfTestMarkerHistoryEntry
	history    []repo.SelfTestHistoryEntry
	listErr    error
	execution  *selftestsvc.Execution
	selectErr  error
	repo       repo.SelfTestMarkerRepository
	report     selftestsvc.Report
	observed   []state.SelfTestBinding
	observeErr error
}

func (r *rig) adapter() SelfTest {
	return SelfTest{Slot: func(context.Context) (*Slot, error) {
		r.calls = append(r.calls, "slot")
		if r.slotErr != nil {
			return nil, r.slotErr
		}
		return &Slot{
			Markers: func(context.Context, string) ([]repo.SelfTestMarkerHistoryEntry, error) {
				r.calls = append(r.calls, "markers")
				return r.markers, r.listErr
			},
			History: func(context.Context, string) ([]repo.SelfTestHistoryEntry, error) {
				r.calls = append(r.calls, "history")
				return r.history, r.listErr
			},
			Select: func(_ context.Context, workspace, operation string, publication domain.Publication) (*selftestsvc.Execution, error) {
				r.calls = append(r.calls, fmt.Sprintf("select %s %s %s", workspace, operation, publication.Generation))
				return r.execution, r.selectErr
			},
			Reserved: func(workspace, operation string, publication domain.Publication) (*selftestsvc.Execution, error) {
				r.calls = append(r.calls, fmt.Sprintf("reserved %s %s %s", workspace, operation, publication.Generation))
				return r.execution, r.selectErr
			},
			Observe: func(_ context.Context, binding state.SelfTestBinding) (selftestsvc.Report, error) {
				r.calls = append(r.calls, "observe")
				r.observed = append(r.observed, binding)
				return r.report, r.observeErr
			},
			MarkerRepository: func() repo.SelfTestMarkerRepository {
				r.calls = append(r.calls, "repository")
				return r.repo
			},
			Owner: func() selftestsvc.Owner {
				return selftestsvc.Owner{OwnerID: "owner", ProfileID: "profile", ComputerID: "computer"}
			},
		}, nil
	}}
}

func (r *rig) call(t *testing.T, method string, request desktop.Request) string {
	t.Helper()
	out, err := r.adapter().Methods()[method].Handle(context.Background(), request)
	if err != nil || out == nil {
		return fmt.Sprint("error ", out, err)
	}
	return out.Status + " " + out.Code + " " + string(out.Data)
}

func startBody(t *testing.T, workspace string) []byte {
	t.Helper()
	raw, err := json.Marshal(wire.ComputerSelfTestStart{Publication: testPublication, WorkspaceId: workspace})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func historyBody(t *testing.T, workspace string) []byte {
	t.Helper()
	raw, err := json.Marshal(wire.ComputerSelfTestHistoryRequest{WorkspaceId: workspace})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// Registry parity: the six self-test methods keep their names and their
// Concurrent registration across the move out of boot.
func TestMethodsNameTheSixConcurrentSelfTestOperations(t *testing.T) {
	var got []string
	for name, method := range (SelfTest{}).Methods() {
		if method.Handle == nil {
			t.Fatalf("%s has no handler", name)
		}
		got = append(got, fmt.Sprintf("%s concurrent=%t", name, method.Concurrent))
	}
	slices.Sort(got)
	want := []string{
		"computer.selftest.history concurrent=true",
		"computer.selftest.marker.begin concurrent=true",
		"computer.selftest.marker.history concurrent=true",
		"computer.selftest.observe concurrent=true",
		"computer.selftest.reserve concurrent=true",
		"computer.selftest.start concurrent=true",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("self-test registry changed:\n%s", strings.Join(got, "\n"))
	}
}

// Every malformed request, including one whose operation ID presence is
// wrong for its method, is refused before its slot is selected.
func TestMalformedRequestsAreRefusedBeforeTheSlot(t *testing.T) {
	start := startBody(t, "work")
	history := historyBody(t, "work")
	version := "4"
	observe, _ := json.Marshal(wire.ComputerSelfTestObserve{OperationId: testOperation, WorkspaceId: "work", ComputerGeneration: "3", PlanVersion: &version})
	for _, c := range []struct {
		method    string
		operation string
		body      []byte
	}{
		{"computer.selftest.marker.history", "unexpected", history},
		{"computer.selftest.marker.history", "", []byte(`{}`)},
		{"computer.selftest.marker.history", "", []byte(`{"workspaceId":"work"`)},
		{"computer.selftest.marker.begin", "", start},
		{"computer.selftest.marker.begin", testOperation, []byte(`{}`)},
		{"computer.selftest.history", "unexpected", history},
		{"computer.selftest.history", "", []byte(`[]`)},
		{"computer.selftest.reserve", "", start},
		{"computer.selftest.reserve", testOperation, history},
		{"computer.selftest.start", "", start},
		{"computer.selftest.start", testOperation, []byte(`{}`)},
		{"computer.selftest.observe", "unexpected", observe},
		{"computer.selftest.observe", "", start},
	} {
		r := &rig{}
		if got := r.call(t, c.method, desktop.Request{OperationID: c.operation, Body: c.body}); got != "refused invalid_ingress_request " || len(r.calls) != 0 {
			t.Fatalf("%s %q %s: %s %v", c.method, c.operation, c.body, got, r.calls)
		}
	}
}

// A slot the session refuses is the store unavailable on every method, and
// nothing past the selection runs.
func TestAMissingSlotIsUnavailable(t *testing.T) {
	version := "4"
	observe, _ := json.Marshal(wire.ComputerSelfTestObserve{OperationId: testOperation, WorkspaceId: "work", ComputerGeneration: "3", PlanVersion: &version})
	for method, request := range map[string]desktop.Request{
		"computer.selftest.marker.history": {Body: historyBody(t, "work")},
		"computer.selftest.marker.begin":   {OperationID: testOperation, Body: startBody(t, "work")},
		"computer.selftest.history":        {Body: historyBody(t, "work")},
		"computer.selftest.reserve":        {OperationID: testOperation, Body: startBody(t, "work")},
		"computer.selftest.start":          {OperationID: testOperation, Body: startBody(t, "work")},
		"computer.selftest.observe":        {Body: observe},
	} {
		r := &rig{slotErr: errors.New("no slot")}
		if got := r.call(t, method, request); got != "unavailable COMPUTER_AUTHORITY_STORE_UNAVAILABLE " || !slices.Equal(r.calls, []string{"slot"}) {
			t.Fatalf("%s: %s %v", method, got, r.calls)
		}
	}
}
