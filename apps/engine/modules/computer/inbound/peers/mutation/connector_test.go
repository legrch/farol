package mutation

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

func TestConnectorContractResultCopiesIndependentDTOs(t *testing.T) {
	before := strings.Repeat("b", 64)
	source := &app.ConnectorResult{
		OperationID: "op", WorkspaceID: "work", RelativePath: "note.md", ComputerGeneration: 7,
		Origin: domain.ConnectorOrigin{BuildID: "build", BackendGeneration: "backend", RuntimeID: "runtime", ConnectorGeneration: 2, SessionID: "session", TaskID: "task", ParticipantID: "participant", TurnID: "turn", CallID: "call", TaskEpoch: 3, Generation: 4, Operation: domain.EditKind},
		Phase:  "completed", Publication: "durable",
		Receipt: &app.Receipt{Operation: "edit", RelativePath: "note.md", Bytes: 3, Replacements: 1, BeforeSHA256: &before, AfterSHA256: strings.Repeat("c", 64)},
	}
	response, err := connectorResult(source)
	if err != nil || response == nil || response.Receipt == nil {
		t.Fatalf("response=%#v error=%v", response, err)
	}
	expected := *response
	expectedReceipt := *response.Receipt
	source.OperationID, source.WorkspaceID, source.RelativePath = "changed-op", "changed-work", "changed-path"
	source.Origin = domain.ConnectorOrigin{}
	source.ComputerGeneration, source.Phase, source.Publication = 999, "changed-phase", "changed-publication"
	*source.Receipt.BeforeSHA256 = "changed-before"
	source.Receipt.AfterSHA256 = "changed-after"
	if response.OperationID != expected.OperationID || response.WorkspaceID != expected.WorkspaceID || response.RelativePath != expected.RelativePath || response.ComputerGeneration != expected.ComputerGeneration || response.Origin != expected.Origin || response.Phase != expected.Phase || response.Publication != expected.Publication || *response.Receipt.BeforeSHA256 != strings.Repeat("b", 64) || response.Receipt.AfterSHA256 != expectedReceipt.AfterSHA256 {
		t.Fatal("public response aliases app fields")
	}
	response.Receipt.Bytes = 999
	*response.Receipt.BeforeSHA256 = "caller-before"
	if source.Receipt.Bytes != 3 || *source.Receipt.BeforeSHA256 != "changed-before" {
		t.Fatal("app receipt aliases public response")
	}
	source.Receipt = nil
	source.Phase, source.Publication = "outcome_unknown", "memory_only"
	source.Failure = &app.Failure{Code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN", Source: "native-workspace"}
	response, err = connectorResult(source)
	if err != nil || response.Receipt != nil || response.Phase != "outcome_unknown" || response.Publication != "memory_only" || response.Failure == nil || *response.Failure != (OutcomeFailure{Code: source.Failure.Code, Source: source.Failure.Source, Retry: "never"}) {
		t.Fatalf("lost terminal failure: %#v %v", response, err)
	}
	source.Failure.Code = "app changed"
	response.Failure.Source = "caller changed"
	if response.Failure.Code != "WORKSPACE_MUTATION_OUTCOME_UNKNOWN" || source.Failure.Source != "native-workspace" {
		t.Fatal("failure DTO aliases app")
	}
	if reflect.TypeOf(ConnectorOrigin{}) == reflect.TypeOf(domain.ConnectorOrigin{}) || reflect.TypeOf(ConnectorResponse{}) == reflect.TypeOf(app.ConnectorResult{}) {
		t.Fatal("contract DTO is an app/domain alias")
	}
}

func TestConnectorContractNilSuccessFailsClosed(t *testing.T) {
	response, err := connectorResult(nil)
	var failure *Failure
	if response != nil || !errors.As(err, &failure) || *failure != (Failure{Code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN", Source: "operation-store", Retry: "never"}) {
		t.Fatal(response, err)
	}
}

func TestConnectorContractFullUint64ConnectorGenerationMapping(t *testing.T) {
	for _, generation := range []uint64{9007199254740993, ^uint64(0)} {
		source := &app.ConnectorResult{Origin: domain.ConnectorOrigin{ConnectorGeneration: generation}}
		response, err := connectorResult(source)
		if err != nil || response == nil || response.Origin.ConnectorGeneration != generation {
			t.Fatalf("connector generation %d lost precision: %#v %v", generation, response, err)
		}
		source.Origin.ConnectorGeneration = 1
		if response.Origin.ConnectorGeneration != generation {
			t.Fatal("connector generation aliases app origin")
		}
	}
}
