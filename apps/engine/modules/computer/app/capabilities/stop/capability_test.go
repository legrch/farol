package stop

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

func TestOriginalStopOwnerRefusesAnotherConnectorGeneration(t *testing.T) {
	owner, store, _ := originalStopService()
	other := originalStopSelection()
	other.ConnectorGeneration = "99"
	if result, err := owner.Begin(context.Background(), other); !errors.Is(err, domain.ErrStopRefused) || result != nil || store.begins != 0 {
		t.Fatal("another generation was recorded", err)
	}
}
