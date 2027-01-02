package read

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
)

func TestAFailureIsAnsweredByItsKind(t *testing.T) {
	for _, row := range []struct {
		err    error
		status string
		code   string
	}{
		{errRequest, "refused", "invalid_ingress_request"},
		{failure.New(failure.Refused, "NO"), "refused", "NO"},
		{failure.New(failure.Unknown, "LOST"), "unknown", "LOST"},
		{failure.New(failure.Unavailable, "AWAY"), "unknown", "AWAY"},
		{errors.New("private detail"), "unknown", unconfirmed},
	} {
		if out, err := refusal(row.err); err != nil || out.Status != row.status || out.Code != row.code || out.Data != nil {
			t.Error(row, out, err)
		}
	}
}
