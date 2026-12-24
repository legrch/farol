package settings

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/services/delivery"
	mutationct "github.com/legrch/farol/apps/engine/modules/computer/contracts/mutation"
	wire "github.com/legrch/farol/gen/desktop/v1"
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
	want := &delivery.Outcome{OperationID: routeOperation, WorkspaceID: "work", ComputerGeneration: 3, Phase: "completed", Publication: "durable",
		Receipt: &delivery.EffectReceipt{Operation: "edit", RelativePath: "note.md", Bytes: 7, Replacements: 2, BeforeSHA256: &before, AfterSHA256: strings.Repeat("b", 64)}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("completed %+v %v", got, err)
	}
	projected := completed()
	projected.Phase, projected.Publication, projected.Receipt = "outcome_unknown", "memory_only", nil
	projected.Failure = &wire.ComputerMutationFailure{Code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN", Source: "operation-store", Retry: "never"}
	failed := &delivery.Outcome{OperationID: routeOperation, WorkspaceID: "work", ComputerGeneration: 3, Phase: "outcome_unknown", Publication: "memory_only", Failure: &delivery.Failure{Code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN", Source: "operation-store"}}
	back, err := ResponseFromWire(projected, nil)
	if err != nil || !reflect.DeepEqual(back, failed) {
		t.Fatalf("failure back %+v %v", back, err)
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
