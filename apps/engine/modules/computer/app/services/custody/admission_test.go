package custody

import (
	"context"
	"testing"
)

func TestCanceledCallerLeavesTheGateFree(t *testing.T) {
	g := make(gate, 1)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if g.enter(ctx) || len(g) != 0 {
		t.Fatal("a canceled caller held the gate")
	}
	if !g.enter(t.Context()) {
		t.Fatal("the next caller was refused")
	}
	g.unlock()
}
