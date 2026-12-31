package handoff

import (
	"context"
	"testing"
)

func TestEndingSaysThatTheEndBegan(t *testing.T) {
	s := served(controlling)
	if s.Ending() {
		t.Fatal("ended before any end")
	}
	s.Settle(context.Background())
	if !s.Ending() {
		t.Fatal("the end did not show")
	}
}
