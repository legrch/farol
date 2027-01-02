package envelope

import (
	"errors"
	"fmt"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
)

func TestARefusalHasTheStatusOfItsKindAndItsOwnCode(t *testing.T) {
	other := errors.New("other")
	refused := failure.New(failure.Refused, "REFUSED")
	for name, row := range map[string]struct {
		err    error
		status string
		code   string
	}{
		"refused":     {refused, "refused", "REFUSED"},
		"unavailable": {failure.New(failure.Unavailable, "UNAVAILABLE"), "unavailable", "UNAVAILABLE"},
		"unknown":     {failure.New(failure.Unknown, "UNKNOWN"), "unknown", "UNKNOWN"},
		"failed":      {failure.New(failure.Failed, "FAILED"), "unknown", "FAILED"},
		"wrapped":     {fmt.Errorf("step: %w", refused), "refused", "REFUSED"},
		// What is joined to it may have written.
		"joined with an unclassified error": {errors.Join(refused, other), "unknown", "REFUSED"},
		"joined with an unknown one":        {errors.Join(refused, failure.New(failure.Unknown, "UNKNOWN")), "unknown", "REFUSED"},
		"an unknown cause":                  {failure.Wrap(failure.Refused, "CODE", failure.New(failure.Unknown, "UNKNOWN")), "unknown", "CODE"},
	} {
		out, err := Refusal(row.err)
		if err != nil || out.Status != row.status || out.Code != row.code || out.Data != nil {
			t.Error(name, out, err)
		}
	}
	for _, err := range []error{other, errors.Join(other, other), nil} {
		if out, failed := Refusal(err); out != nil || failed != err {
			t.Error(err, out, failed)
		}
	}
}
