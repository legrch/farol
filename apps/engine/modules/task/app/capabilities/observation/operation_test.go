package observation_test

import (
	"context"
	"testing"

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
		if found, err := e.Observation.Operation(context.Background(), &granted, operation); found != nil || err != want {
			t.Fatal(operation, found, err)
		}
	}
}
