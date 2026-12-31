package session

import "testing"

func TestDispatchValid(t *testing.T) {
	for _, tc := range []struct {
		dispatch Dispatch
		want     bool
	}{
		{NotObserved, true},
		{Observed, true},
		{ResultReceived, true},
		{"", false},
		{"resubmitted", false},
	} {
		if got := tc.dispatch.Valid(); got != tc.want {
			t.Errorf("Dispatch(%q).Valid() = %v, want %v", tc.dispatch, got, tc.want)
		}
	}
}
