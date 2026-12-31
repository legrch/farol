package admission

import (
	"context"
	"testing"
)

func TestNewIsHeldByNobody(t *testing.T) {
	s := New()
	if err := s.Enter(context.Background()); err != nil {
		t.Fatalf("first Enter: %v", err)
	}
	s.Leave()
}
