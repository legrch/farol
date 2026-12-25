package intent

import (
	"errors"
	"fmt"
	"testing"
)

func TestIntentRefusalReportsItsTextThroughAWrap(t *testing.T) {
	refusal := Refusal("busy")
	var found Refusal
	if refusal.Error() != "busy" || !errors.As(fmt.Errorf("promote: %w", refusal), &found) || found != refusal || !errors.Is(found, refusal) {
		t.Fatal(refusal.Error(), found)
	}
}
