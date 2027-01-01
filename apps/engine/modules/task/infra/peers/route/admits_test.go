package route

import (
	"context"
	"testing"
)

func TestAdmitsRefusesAnAbsentContract(t *testing.T) {
	ctx, s := context.Background(), Client{}
	if _, err := s.Admits(ctx); err == nil {
		t.Error("admits")
	}
}
