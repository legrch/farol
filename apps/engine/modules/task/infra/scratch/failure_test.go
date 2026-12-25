package scratch

import (
	"errors"
	"testing"

	"github.com/legrch/farol/pkg/profile"
)

// The profile boundary's refusal and unknown-cleanup classifications survive
// translation; every other diagnostic collapses to Unavailable.
func TestTaskReadScratchCPUProfileFailureClassification(t *testing.T) {
	for _, test := range []struct {
		cause   error
		code    Code
		unknown bool
	}{
		{profile.Fail(profile.Refused), Refused, false},
		{profile.Fail(profile.CleanupUnknown), CloseUnknown, true},
		{profile.Fail(profile.Unavailable), Unavailable, false},
		{profile.Fail(profile.Invalid), Unavailable, false},
		{fail(NonEmpty), NonEmpty, false},
	} {
		got := classify(test.cause)
		requireCode(t, got, test.code)
		var f *Failure
		if !errors.As(got, &f) || f.OutcomeUnknown() != test.unknown || got.Error() != string(test.code) {
			t.Fatal("classification changed", test.cause, got)
		}
	}
}
