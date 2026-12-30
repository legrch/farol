package claim

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/fence"
)

func TestFixtureReadsWithoutTheGates(t *testing.T) {
	h := newHarness(t)
	if _, err := h.claims.Claim(context.Background(), ClaimCommand{OperationID: "op"}); err != nil {
		t.Fatal(err)
	}
	h.root.Lock()
	defer h.root.Unlock()
	if claims := FixtureOf(h.claims); claims.Len() != 1 || claims.State("op") != fence.Pending {
		t.Fatal("fixture reads")
	}
}
