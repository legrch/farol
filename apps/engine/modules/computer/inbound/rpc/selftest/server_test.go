package selftest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	selftestsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/selftest"
	connectorwire "github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/selftest"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

const testOperation = "00000000-0000-4000-8000-000000000001"

var testPublication = wire.ComputerAuthorityPublication{Fence: "1", StoreRevision: "4", SettingsRevision: "8", Generation: "3", ApprovalDigest: strings.Repeat("a", 64), PublishOperationId: "publication"}

// rig is one server over a recording slot. Each operation answers from its
// field and records its name in calls.
type rig struct {
	calls      []string
	slotErr    error
	markers    []selftest.MarkerHistoryEntry
	history    []selftest.HistoryEntry
	listErr    error
	execution  *selftestsvc.Execution
	selectErr  error
	repo       repo.SelfTestMarkerRepository
	report     selftest.Report
	observed   []state.SelfTestBinding
	observeErr error
}

func (r *rig) selected() func(context.Context) (*selftestsvc.Slot, error) {
	return func(context.Context) (*selftestsvc.Slot, error) {
		r.calls = append(r.calls, "slot")
		if r.slotErr != nil {
			return nil, r.slotErr
		}
		return &selftestsvc.Slot{
			Markers: func(context.Context, string) ([]selftest.MarkerHistoryEntry, error) {
				r.calls = append(r.calls, "markers")
				return r.markers, r.listErr
			},
			History: func(context.Context, string) ([]selftest.HistoryEntry, error) {
				r.calls = append(r.calls, "history")
				return r.history, r.listErr
			},
			Select: func(_ context.Context, workspace, operation string, publication connectorwire.Publication) (*selftestsvc.Execution, error) {
				r.calls = append(r.calls, fmt.Sprintf("select %s %s %s", workspace, operation, publication.Generation))
				return r.execution, r.selectErr
			},
			Reserved: func(workspace, operation string, publication connectorwire.Publication) (*selftestsvc.Execution, error) {
				r.calls = append(r.calls, fmt.Sprintf("reserved %s %s %s", workspace, operation, publication.Generation))
				return r.execution, r.selectErr
			},
			Observe: func(_ context.Context, binding state.SelfTestBinding) (selftest.Report, error) {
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
	}
}

// opened are the methods over r, opened as boot does.
func (r *rig) opened(t *testing.T) map[string]envelope.Method {
	t.Helper()
	server := connect.NewServer()
	New(r.selected()).Register(server)
	methods, err := rpc.Bind(server, invocation.Name,
		computerv1connect.SelfTestServiceMarkerHistoryProcedure, computerv1connect.SelfTestServiceMarkerBeginProcedure,
		computerv1connect.SelfTestServiceHistoryProcedure, computerv1connect.SelfTestServiceReserveProcedure,
		computerv1connect.SelfTestServiceStartProcedure, computerv1connect.SelfTestServiceObserveProcedure)
	if err != nil {
		t.Fatal(err)
	}
	return Methods(methods)
}

func (r *rig) call(t *testing.T, method string, request envelope.Request) string {
	t.Helper()
	out, err := r.opened(t)[method].Handle(context.Background(), request)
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

// Registry parity: the six self-test methods keep their names, are all served
// beside the other calls, and the effects alone name an operation.
func TestMethodsNameTheSixConcurrentSelfTestOperations(t *testing.T) {
	var got []string
	for name, method := range (&rig{}).opened(t) {
		got = append(got, fmt.Sprintf("%s concurrent=%t effect=%t gone=%t", name, method.Concurrent, wire.RequiresOperationID(name), method.PeerGone != nil))
	}
	slices.Sort(got)
	want := []string{
		"computer.selftest.history concurrent=true effect=false gone=false",
		"computer.selftest.marker.begin concurrent=true effect=true gone=false",
		"computer.selftest.marker.history concurrent=true effect=false gone=false",
		"computer.selftest.observe concurrent=true effect=false gone=false",
		"computer.selftest.reserve concurrent=true effect=true gone=false",
		"computer.selftest.start concurrent=true effect=true gone=false",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("self-test registry changed:\n%s", strings.Join(got, "\n"))
	}
}

// A caller that left before the method began selects no slot.
func TestACallerThatLeftReachesNoSlot(t *testing.T) {
	gone, leave := context.WithCancel(t.Context())
	leave()
	for method, request := range admitted(t) {
		r := &rig{}
		out, err := r.opened(t)[method].Handle(gone, request)
		if out != nil || !errors.Is(err, context.Canceled) || len(r.calls) != 0 {
			t.Fatal(method, out, err, r.calls)
		}
	}
}

// admitted is one admitted request of every method.
func admitted(t *testing.T) map[string]envelope.Request {
	t.Helper()
	version := "4"
	observe, _ := json.Marshal(wire.ComputerSelfTestObserve{OperationId: testOperation, WorkspaceId: "work", ComputerGeneration: "3", PlanVersion: &version})
	return map[string]envelope.Request{
		"computer.selftest.marker.history": {Body: historyBody(t, "work")},
		"computer.selftest.marker.begin":   {OperationID: testOperation, Body: startBody(t, "work")},
		"computer.selftest.history":        {Body: historyBody(t, "work")},
		"computer.selftest.reserve":        {OperationID: testOperation, Body: startBody(t, "work")},
		"computer.selftest.start":          {OperationID: testOperation, Body: startBody(t, "work")},
		"computer.selftest.observe":        {Body: observe},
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
		if got := r.call(t, c.method, envelope.Request{OperationID: c.operation, Body: c.body}); got != "refused invalid_ingress_request " || len(r.calls) != 0 {
			t.Fatalf("%s %q %s: %s %v", c.method, c.operation, c.body, got, r.calls)
		}
	}
}

// A slot the session refuses is the store unavailable on every method, and
// nothing past the selection runs.
func TestAMissingSlotIsUnavailable(t *testing.T) {
	for method, request := range admitted(t) {
		r := &rig{slotErr: errors.New("no slot")}
		if got := r.call(t, method, request); got != "unavailable COMPUTER_AUTHORITY_STORE_UNAVAILABLE " || !slices.Equal(r.calls, []string{"slot"}) {
			t.Fatalf("%s: %s %v", method, got, r.calls)
		}
	}
}
