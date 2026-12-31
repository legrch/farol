package stop

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

// An ended call forgets nothing.
func TestForgetReleasedStopRefusesAnEndedCall(t *testing.T) {
	owner, _, _ := originalStopService()
	if err := owner.ForgetReleasedStop(context.Background()); err != nil {
		t.Fatal(err)
	}
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	if err := owner.ForgetReleasedStop(ended); !errors.Is(err, domain.ErrStopRefused) {
		t.Fatal(err)
	}
}
