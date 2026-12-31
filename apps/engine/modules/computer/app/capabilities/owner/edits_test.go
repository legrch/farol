package owner

import (
	"context"
	"testing"

	computercapability "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

func TestEditsOfNoOwnerRefuse(t *testing.T) {
	var absent *Capability
	const invalid = "COMPUTER_INVALID_REQUEST (contract)"
	if _, err := absent.Edits().Execute(context.Background(), computercapability.EditSelection{}, computercapability.EditInput{}); err == nil || err.Error() != invalid {
		t.Fatal("edit", err)
	}
	if _, err := absent.Edits().Observe(context.Background(), computercapability.EditSelection{}, computercapability.EditObservation{}); err == nil || err.Error() != invalid {
		t.Fatal("observe", err)
	}
}
