package observation_test

import (
	"context"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/tests/support/handofffixture"
)

func TestAnOperationThatIsNotThereIsNotFound(t *testing.T) {
	e := handofffixture.Start(t)
	granted := e.Grant
	for operation, want := range map[string]error{
		"":      domain.ErrInvalid,
		"never": domain.ErrNotFound,
	} {
		if found, err := e.Observation.Operation(context.Background(), capabilityport.OperationParams{
			Grant:       &granted,
			OperationID: operation,
		}); found != nil || err != want {
			t.Fatal(operation, found, err)
		}
	}
}
