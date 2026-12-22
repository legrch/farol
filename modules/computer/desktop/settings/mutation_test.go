package settings

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/port"
	delivery "github.com/legrch/farol/modules/computer/app/services/settingsdelivery"
	mutationct "github.com/legrch/farol/modules/computer/contracts/mutation"
	"github.com/legrch/farol/transport/desktop"
)

func TestMutationMethodsParseAndMapOneCall(t *testing.T) {
	_, _, _, in := deliveryRoute(t)
	var edited []wire.ComputerSettingsEditRequest
	var operations []string
	var reads []wire.ComputerSettingsMutationRead
	methods := Mutation{
		Edit: func(_ context.Context, operation string, v wire.ComputerSettingsEditRequest) (*wire.ComputerSettingsMutationResponse, error) {
			operations, edited = append(operations, operation), append(edited, v)
			return nil, &mutationct.Failure{Code: "AUTHORITY_PATH_DENIED"}
		},
		Read: func(_ context.Context, v wire.ComputerSettingsMutationRead) (*wire.ComputerSettingsMutationResponse, error) {
			reads = append(reads, v)
			return nil, &mutationct.Failure{Code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN"}
		},
	}.Methods()
	if len(methods) != 2 || !methods["computer.settings.edit"].Concurrent || !methods["computer.settings.mutation.read"].Concurrent {
		t.Fatal("method set", methods)
	}
	call := func(method, operation string, body []byte) string {
		t.Helper()
		out, err := methods[method].Handle(context.Background(), desktop.Request{OperationID: operation, Body: body})
		if err != nil {
			t.Fatal(err)
		}
		return out.Status + " " + out.Code
	}
	edit, _ := json.Marshal(in.Request)
	observation := wire.ComputerSettingsMutationRead{OperationId: routeOperation, WorkspaceId: routeWorkspace, RelativePath: "note.md", ComputerGeneration: "3"}
	read, _ := json.Marshal(observation)
	if got := call("computer.settings.edit", "op", edit); got != "refused AUTHORITY_PATH_DENIED" || !reflect.DeepEqual(operations, []string{"op"}) || !reflect.DeepEqual(edited, []wire.ComputerSettingsEditRequest{in.Request}) {
		t.Fatal(got, operations, edited)
	}
	if got := call("computer.settings.mutation.read", "", read); got != "unknown WORKSPACE_MUTATION_OUTCOME_UNKNOWN" || !reflect.DeepEqual(reads, []wire.ComputerSettingsMutationRead{observation}) {
		t.Fatal(got, reads)
	}
	oversized := append(append([]byte{}, edit...), []byte(strings.Repeat(" ", 512*1024))...)
	for name, got := range map[string]string{
		"no-operation":    call("computer.settings.edit", "", edit),
		"oversized":       call("computer.settings.edit", "op", oversized),
		"duplicate":       call("computer.settings.edit", "op", append([]byte(`{"workspaceId":"work",`), edit[1:]...)),
		"shape":           call("computer.settings.edit", "op", []byte(`{}`)),
		"read-operation":  call("computer.settings.mutation.read", "op", read),
		"read-duplicate":  call("computer.settings.mutation.read", "", append([]byte(`{"workspaceId":"work",`), read[1:]...)),
		"read-shape":      call("computer.settings.mutation.read", "", []byte(`{}`)),
		"read-extraneous": call("computer.settings.mutation.read", "", []byte(strings.TrimSuffix(string(read), "}")+`,"ownerId":"other"}`)),
	} {
		if got != "refused invalid_ingress_request" {
			t.Fatal(name, got)
		}
	}
	if len(edited) != 1 || len(reads) != 1 {
		t.Fatal("refused request reached the owner")
	}
}

func TestMutationWireOfADispatchedDelivery(t *testing.T) {
	_, _, _, in := deliveryRoute(t)
	request := delivery.EditRequest{WorkspaceID: routeWorkspace, Authority: publicationFromWire(in.Request.Publication),
		Operation: delivery.Edit{RelativePath: "note.md", ExpectedSHA256: in.Request.ExpectedSHA256, Edits: []delivery.TextEdit{{OldText: "old", NewText: "new"}}}}
	if got := EditToWire(request); !reflect.DeepEqual(got, in.Request) {
		t.Fatalf("%+v", got)
	}
	got := ReadToWire(delivery.Selection{OperationID: routeOperation, ComputerGeneration: 3}, delivery.Observation{WorkspaceID: routeWorkspace, RelativePath: "note.md"})
	if got != (wire.ComputerSettingsMutationRead{OperationId: routeOperation, WorkspaceId: routeWorkspace, RelativePath: "note.md", ComputerGeneration: "3"}) {
		t.Fatalf("%+v", got)
	}
}

// The retained observer answers only the exact original identity: a contract
// that cannot observe is classified, and no response is disclosed.
func TestRetainedObserverDisclosesNothingWithoutAResult(t *testing.T) {
	observer := Retain(mutationct.NewOwnerObservation(nil))
	answer, err := observer.Observe(context.Background(), port.SettingsObservation{OperationID: "op", Workspace: "work", Path: "note.md", Generation: 3})
	if answer != nil || err == nil {
		t.Fatal("answer without a reader", answer, err)
	}
}
