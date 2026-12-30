package stop

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	journal "github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
)

// A start reads every original Stop, and reads no answer as no Stop.
func TestAStartReadsTheOriginalStops(t *testing.T) {
	owner, _, _ := originalStopService()
	var stops capability.StartStops = owner
	if _, _, err := owner.Begin(context.Background(), originalStopSelection()); err != nil {
		t.Fatal(err)
	}
	ledger, err := stops.Status(context.Background())
	if err != nil || len(ledger.Entries) != 1 || ledger.Entries[0].Request.OperationID != stopTestParent {
		t.Fatal(ledger, err)
	}
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := stops.Status(ended); !errors.Is(err, journal.ErrStopRefused) {
		t.Fatal(err)
	}
}
