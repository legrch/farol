package domain

import "testing"

// The text is closed: the failure kind never reaches it.
func TestProcessProbeFailureText(t *testing.T) {
	for kind := ProcessProbeUnknown; kind <= ProcessProbeStartFailure; kind++ {
		if got := (&ProcessProbeFailure{Kind: kind}).Error(); got != "release_process_observation_failed" {
			t.Fatalf("kind %d text %q", kind, got)
		}
	}
}
