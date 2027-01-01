package route

import (
	"context"
	"testing"
)

func TestClearRefusesAnAbsentContract(t *testing.T) {
	ctx, s := context.Background(), Client{}
	if _, err := s.Clear(ctx); err == nil {
		t.Error("clear")
	}
}
