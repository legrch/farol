package publication

import (
	"context"
	"testing"
)

func TestRetiringFollowsTheFreeze(t *testing.T) {
	h := newHarness(t)
	if h.svc.Retiring() {
		t.Fatal("a fresh root retires")
	}
	if err := h.svc.Freeze(context.Background()); err != nil || !h.svc.Retiring() {
		t.Fatal("a frozen root does not retire", err)
	}
}
