package history

import (
	"context"
	"testing"
)

func TestHistoryListRejectsMalformedPageOrRevokedLease(t *testing.T) {
	for _, fault := range []string{"nil", "anchor", "offset", "total", "missing", "duplicate", "withdraw"} {
		t.Run(fault, func(t *testing.T) {
			r, s, a, results, _ := historyFixture(t)
			s.pageFault = fault
			if fault == "withdraw" {
				s.hook = func() { a.revision++ }
			}
			got, err := r.ListAnswers(context.Background(), ListAnswersQuery{})
			if err == nil || got != nil || results.reads != 0 {
				t.Fatal("invalid page disclosed", err)
			}
		})
	}
}
