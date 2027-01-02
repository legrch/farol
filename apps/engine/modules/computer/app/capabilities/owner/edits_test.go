package owner

import (
	"context"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

func TestEditsOfNoOwnerRefuse(t *testing.T) {
	var absent *Capability
	const invalid = "COMPUTER_INVALID_REQUEST (contract)"
	if _, err := absent.Edits().Execute(context.Background(), capabilityport.SettingsEditsExecuteParams{
		Selected: mutation.SettingsSelection{},
		Input:    capabilityport.EditInput{},
	}); err == nil || err.Error() != invalid {
		t.Fatal("edit", err)
	}
	if _, err := absent.Edits().Observe(context.Background(), capabilityport.SettingsEditsObserveParams{
		Selected:    mutation.SettingsSelection{},
		Observation: capabilityport.EditObservation{},
	}); err == nil || err.Error() != invalid {
		t.Fatal("observe", err)
	}
}
