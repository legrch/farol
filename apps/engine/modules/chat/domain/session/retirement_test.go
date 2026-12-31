package session

import "testing"

func TestResumeSourceRetirementCleanupOnlyFromTheRetirementStops(t *testing.T) {
	checkpoint, host := "c", "h"
	for _, tc := range []struct {
		code string
		ok   bool
	}{
		{retirementUnknown, true},
		{retirementSuperseded, true},
		{cleanupFailed, true},
		{retirementStore, true},
		{"CONTEXT_INVALID_TRANSITION", false},
	} {
		code := tc.code
		s := Session{Phase: Blocked, Operation: &Operation{CheckpointID: &checkpoint, HostContextRef: &host}, BlockedCode: &code}
		got, err := s.ResumeSourceRetirementCleanup()
		if tc.ok != (err == nil) {
			t.Errorf("%s: err %v", code, err)
		}
		if tc.ok && got.Phase != HostContextConfirmed {
			t.Errorf("%s resumed as %s", code, got.Phase)
		}
	}
}
