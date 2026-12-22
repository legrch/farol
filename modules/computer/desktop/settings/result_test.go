package settings

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
	delivery "github.com/legrch/farol/modules/computer/app/services/settingsdelivery"
	mutationct "github.com/legrch/farol/modules/computer/contracts/mutation"
)

func TestSettingsDeliveryResponseMapping(t *testing.T) {
	lost := errors.New("lost")
	if _, err := ResponseFromWire(nil, lost); err != lost {
		t.Fatal(err)
	}
	before := strings.Repeat("a", 64)
	completed := func() *wire.ComputerSettingsMutationResponse {
		hash := before
		return &wire.ComputerSettingsMutationResponse{OperationId: routeOperation, WorkspaceId: "work", ComputerGeneration: "3", Phase: "completed", Publication: "durable",
			Receipt: &wire.ComputerMutationReceipt{Operation: "edit", RelativePath: "note.md", Bytes: "7", Replacements: 2, BeforeSHA256: &hash, AfterSHA256: strings.Repeat("b", 64)}}
	}
	badGeneration, badBytes := completed(), completed()
	badGeneration.ComputerGeneration = "x"
	badBytes.Receipt.Bytes = "x"
	for _, value := range []*wire.ComputerSettingsMutationResponse{nil, badGeneration, badBytes} {
		if _, err := ResponseFromWire(value, nil); !errors.Is(err, delivery.ErrInvalid) {
			t.Fatal(value, err)
		}
	}
	source := completed()
	got, err := ResponseFromWire(source, nil)
	*source.Receipt.BeforeSHA256 = "changed"
	want := &delivery.Response{OperationID: routeOperation, WorkspaceID: "work", ComputerGeneration: 3, Phase: "completed", Publication: "durable",
		Receipt: &delivery.EffectReceipt{Operation: "edit", RelativePath: "note.md", Bytes: 7, Replacements: 2, BeforeSHA256: &before, AfterSHA256: strings.Repeat("b", 64)}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("completed %+v %v", got, err)
	}
	pending := delivery.Pending{OperationID: routeOperation, WorkspaceID: "work", RelativePath: "note.md", ComputerGeneration: 3}
	round, err := outcomeToWire(got, pending)
	if err != nil || !reflect.DeepEqual(round, completed()) {
		t.Fatalf("result %+v %v", round, err)
	}
	failed := &delivery.Response{OperationID: routeOperation, WorkspaceID: "work", ComputerGeneration: 3, Phase: "outcome_unknown", Publication: "memory_only", Failure: &delivery.Failure{Code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN", Source: "operation-store"}}
	projected, err := outcomeToWire(failed, pending)
	if err != nil || projected.Failure == nil || projected.Failure.Retry != "never" || projected.Failure.Code != failed.Failure.Code || projected.Failure.Source != failed.Failure.Source {
		t.Fatalf("failure %+v %v", projected, err)
	}
	back, err := ResponseFromWire(projected, nil)
	if err != nil || !reflect.DeepEqual(back, failed) {
		t.Fatalf("failure back %+v %v", back, err)
	}
	if _, err := outcomeToWire(nil, pending); !errors.Is(err, delivery.ErrInvalid) {
		t.Fatal(err)
	}
}

func TestSettingsMutationResultRefusesACrossedAnswer(t *testing.T) {
	hash := strings.Repeat("a", 64)
	exact := func() *mutationct.OwnerResponse {
		before := hash
		return &mutationct.OwnerResponse{OperationID: routeOperation, WorkspaceID: "work", ComputerGeneration: 3, Phase: "completed", Publication: "durable",
			Receipt: &mutationct.Receipt{Operation: "edit", RelativePath: "note.md", Bytes: 7, Replacements: 1, BeforeSHA256: &before, AfterSHA256: hash}}
	}
	if _, err := MutationResult(routeOperation, "work", "note.md", 3, exact()); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*mutationct.OwnerResponse){
		"operation":    func(v *mutationct.OwnerResponse) { v.OperationID = "other" },
		"workspace":    func(v *mutationct.OwnerResponse) { v.WorkspaceID = "other" },
		"generation":   func(v *mutationct.OwnerResponse) { v.ComputerGeneration = 4 },
		"path":         func(v *mutationct.OwnerResponse) { v.Receipt.RelativePath = "other.md" },
		"kind":         func(v *mutationct.OwnerResponse) { v.Receipt.Operation = "write" },
		"bytes":        func(v *mutationct.OwnerResponse) { v.Receipt.Bytes = 8*1024*1024 + 1 },
		"none":         func(v *mutationct.OwnerResponse) { v.Receipt.Replacements = 0 },
		"replacements": func(v *mutationct.OwnerResponse) { v.Receipt.Replacements = 257 },
		"before":       func(v *mutationct.OwnerResponse) { v.Receipt.BeforeSHA256 = nil },
		"phase":        func(v *mutationct.OwnerResponse) { v.Phase = "prepared" },
		"both":         func(v *mutationct.OwnerResponse) { v.Failure = &mutationct.OutcomeFailure{} },
		"publication":  func(v *mutationct.OwnerResponse) { v.Publication = "elsewhere" },
		"retry": func(v *mutationct.OwnerResponse) {
			v.Phase, v.Receipt, v.Failure = "failed", nil, &mutationct.OutcomeFailure{Code: "AUTHORITY_PATH_DENIED", Source: "task-grant", Retry: "safe"}
		},
		"unknown-as-failed": func(v *mutationct.OwnerResponse) {
			v.Phase, v.Receipt, v.Failure = "failed", nil, &mutationct.OutcomeFailure{Code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN", Source: "operation-store", Retry: "never"}
		},
	} {
		out := exact()
		change(out)
		if got, err := MutationResult(routeOperation, "work", "note.md", 3, out); got != nil || err == nil || err.Error() != "settings_mutation_result_crossed" {
			t.Fatal(name, got, err)
		}
	}
	if _, err := MutationResult(routeOperation, "work", "note.md", 3, nil); err == nil {
		t.Fatal("absent answer accepted")
	}
}
