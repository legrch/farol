package profile

import (
	"errors"
	"testing"
)

func TestProfileFailureClassification(t *testing.T) {
	for _, err := range []error{errors.New("private diagnostic"), Fail(Code("unrecognized"))} {
		requireProfileFailure(t, classify(err), Unavailable)
	}
}

func TestProfileFailureIsNonretryableAndKeepsUnknownOutcomeOnlyForCleanup(t *testing.T) {
	for _, code := range []Code{Invalid, Refused, Unavailable, Unsupported, CleanupUnknown} {
		requireProfileFailure(t, classify(Fail(code)), code)
		if Fail(code).Error() != string(code) {
			t.Fatalf("failure text must be exactly its code: %v", Fail(code))
		}
	}
}
