package handoff

import (
	"context"
	"testing"
)

func TestMarkUnknownFencesOnceDespiteCancellation(t *testing.T) {
	m := &memoryStore{}
	s, _ := New(m)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s.markUnknown(ctx)
	if !s.uncertain || !m.fenced {
		t.Fatal("uncertainty left unfenced", s.uncertain, m.fenced)
	}
	m.fenced = false
	s.markUnknown(ctx)
	if m.fenced {
		t.Fatal("fenced twice")
	}
}
