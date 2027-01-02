package profile

import (
	"errors"
	"testing"

	"github.com/legrch/farol/pkg/profile"
)

func TestQualifyAnswersTheFailureOfTheRoots(t *testing.T) {
	for _, qualified := range []*profile.Qualified{nil, {}} {
		err := Client{Qualified: qualified}.Qualify()
		var failure *profile.Failure
		if !errors.As(err, &failure) || failure.Code != profile.Unavailable {
			t.Fatal(err)
		}
	}
}
