package custody

import (
	"errors"
	"testing"
)

func TestNoFailureIsClassifiedHere(t *testing.T) {
	lost := errors.New("lost")
	if outcome, err := refusal(lost); outcome != nil || !errors.Is(err, lost) {
		t.Fatal(outcome, err)
	}
}
