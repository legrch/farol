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
		cause error
		code  Code
	}{
		{profile.Fail(profile.Refused), Refused},
		{profile.Fail(profile.CleanupUnknown), CloseUnknown},
		{profile.Fail(profile.Unavailable), Unavailable},
		{profile.Fail(profile.Invalid), Unavailable},
		{fail(NonEmpty), NonEmpty},
	} {
		got := classify(test.cause)
		requireCode(t, got, test.code)
		var f *Failure
		if !errors.As(got, &f) || f.Code != test.code || got.Error() != string(test.code) {
			t.Fatal("classification changed", test.cause, got)
		}
	}
}
