package stop

import (
	"context"
	"errors"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

// A start reads every original Stop, and reads no answer as no Stop.
func TestAStartReadsTheOriginalStops(t *testing.T) {
	owner, _, _ := originalStopService()
	var stops capabilityport.StartStops = owner
	if _, _, err := owner.Begin(context.Background(), originalStopSelection()); err != nil {
		t.Fatal(err)
	}
	ledger, err := stops.Status(context.Background())
	if err != nil || len(ledger.Entries) != 1 || ledger.Entries[0].Request.OperationID != stopTestParent {
		t.Fatal(ledger, err)
	}
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := stops.Status(ended); !errors.Is(err, domain.ErrStopRefused) {
		t.Fatal(err)
	}
}
