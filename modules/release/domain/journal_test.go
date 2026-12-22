package domain

import (
	"errors"
	"fmt"
	"testing"
)

// A journal code is its own text and stays one comparable value through wraps.
func TestJournalCodeIsItsText(t *testing.T) {
	if JournalUnknown.Error() != "UPDATE_JOURNAL_PERSISTENCE_UNKNOWN" {
		t.Fatalf("text %q", JournalUnknown)
	}
	wrapped := fmt.Errorf("x: %w", JournalChanged)
	var code JournalCode
	if !errors.Is(wrapped, JournalChanged) || errors.Is(wrapped, JournalConflict) || !errors.As(wrapped, &code) || code != JournalChanged {
		t.Fatalf("classification %v %q", wrapped, code)
	}
}
