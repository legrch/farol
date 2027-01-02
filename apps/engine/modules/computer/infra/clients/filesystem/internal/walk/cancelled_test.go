package walk

import (
	"context"
	"testing"

	"github.com/legrch/farol/tests/support/rootfixture"
)

func TestCancelledRefusesOnlyAnEndedRequest(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	if err := Cancelled(ctx); err != nil {
		t.Fatal(err)
	}
	cancel()
	rootfixture.Code(t, Cancelled(ctx), "WORKSPACE_REQUEST_CANCELLED")
}
