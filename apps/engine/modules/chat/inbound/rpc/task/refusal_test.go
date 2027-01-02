package task

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
)

func TestAFailureKeepsItsClass(t *testing.T) {
	for _, row := range []struct {
		err    error
		status string
		code   string
	}{
		{failure.New(failure.Refused, "CODE"), "refused", "CODE"},
		// A step's failure is told as refused also where nothing is ready.
		{failure.New(failure.Unavailable, "CODE"), "refused", "CODE"},
		{failure.New(failure.Unknown, "CODE"), "unknown", "CODE"},
		{errors.New("x"), "unknown", ledgerFailed},
	} {
		if status, code := failed(row.err); status != row.status || code != row.code {
			t.Fatal(row.err, status, code)
		}
	}
}
