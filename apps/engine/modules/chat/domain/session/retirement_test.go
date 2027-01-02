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
		s := Session{
			phase: Blocked,
			operation: &Operation{
				CheckpointID:   &checkpoint,
				HostContextRef: &host,
			},
			blockedCode: &code,
		}
		got, err := s.ResumeSourceRetirementCleanup()
		if tc.ok != (err == nil) {
			t.Errorf("%s: err %v", code, err)
		}
		if tc.ok && got.phase != HostContextConfirmed {
			t.Errorf("%s resumed as %s", code, got.phase)
		}
	}
}

func TestAProofNamesTheCompletedRequestAndItsOperation(t *testing.T) {
	checkpoint, host, other := "c", "h", "another"
	request := Request{"operation-1", RetainedAgent, "boundary-1"}
	retired := Session{
		epoch: 1,
		phase: OldEpochRetired,
		operation: &Operation{
			Request:         request,
			SourceEpoch:     1,
			SummaryDispatch: ResultReceived,
			CheckpointID:    &checkpoint,
			HostContextRef:  &host,
		},
	}
	next, err := retired.ActivateNextEpoch()
	if err != nil || !retired.RetiredBy(next) {
		t.Fatal(next, err)
	}
	for name, change := range map[string]func(*Session){
		"request":   func(s *Session) { s.lastCompletedRequest = &Request{} },
		"operation": func(s *Session) { s.lastCompletedOperationID = &other },
	} {
		changed := next
		change(&changed)
		if retired.RetiredBy(changed) {
			t.Errorf("%s writes a proof", name)
		}
	}
}
