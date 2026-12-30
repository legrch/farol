package stop

import (
	"context"
	"errors"
	"testing"

	journal "github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
)

// An ended call forgets nothing.
func TestForgetReleasedStopRefusesAnEndedCall(t *testing.T) {
	owner, _, _ := originalStopService()
	if err := owner.ForgetReleasedStop(context.Background()); err != nil {
		t.Fatal(err)
	}
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	if err := owner.ForgetReleasedStop(ended); !errors.Is(err, journal.ErrStopRefused) {
		t.Fatal(err)
	}
}
