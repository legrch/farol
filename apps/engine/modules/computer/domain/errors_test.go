package domain

import (
	"errors"
	"fmt"
	"testing"
)

func TestIntentRefusalReportsItsTextThroughAWrap(t *testing.T) {
	refusal := IntentRefusal("busy")
	var found IntentRefusal
	if refusal.Error() != "busy" || !errors.As(fmt.Errorf("promote: %w", refusal), &found) || found != refusal || !errors.Is(found, refusal) {
		t.Fatal(refusal.Error(), found)
	}
}
