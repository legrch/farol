package route

import (
	"context"
	"testing"
)

func TestFactsRefusesAnAbsentContract(t *testing.T) {
	ctx, s := context.Background(), Client{}
	if _, err := s.Facts(ctx); err == nil {
		t.Error("facts")
	}
}
