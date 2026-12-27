package custody

import (
	"context"
	"errors"
	"testing"
)

func TestNoFailureIsClassifiedHere(t *testing.T) {
	lost := errors.New("lost")
	if outcome, err := refusal(lost); outcome != nil || !errors.Is(err, lost) {
		t.Fatal(outcome, err)
	}
	if err := ended(new(struct{})); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
