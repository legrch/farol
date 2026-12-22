package domain

import "testing"

// The update service's refusal writes its code and nothing else.
func TestRefusalTextIsItsCode(t *testing.T) {
	required := true
	if got := (&Refusal{Code: "UPDATE_X", RecoveryRequired: &required}).Error(); got != "UPDATE_X" {
		t.Fatalf("text %q", got)
	}
}
