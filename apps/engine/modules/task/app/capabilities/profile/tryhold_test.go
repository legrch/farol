package profile

import (
	"context"
	"testing"
)

func TestTryHoldIsNothingOverAClosedLifetime(t *testing.T) {
	f := newHandoffFixture(t)
	f.closed.Store(true)
	if f.profile.TryHold(context.Background()) != nil {
		t.Fatal("a closed lifetime lets a look in")
	}
}
