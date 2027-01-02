package mutation

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

func TestProcessRetirement(t *testing.T) {
	var failure *domain.MutationRefusal
	err := ProcessRetirement()
	if !errors.As(err, &failure) || failure.Code != "WORKSPACE_MUTATION_OUTCOME_UNKNOWN" || failure.Source != "operation-store" || failure.Retry != "never" || err.Error() != "WORKSPACE_MUTATION_OUTCOME_UNKNOWN (operation-store)" {
		t.Fatal(err)
	}
}
