package registry

import (
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
)

func TestTheRefusalsKeepTheirCodesAndCertainty(t *testing.T) {
	for _, c := range []struct {
		err  *failure.Error
		code string
		kind failure.Kind
	}{
		{ErrUnavailable, "TASK_STATE_UNAVAILABLE", failure.Refused},
		{ErrUnready, "TASK_STATE_UNAVAILABLE", failure.Unavailable},
		{ErrExcluded, "TASK_ROUTE_UNAVAILABLE", failure.Refused},
		{ErrIdentity, "TASK_IDENTITY_INVALID", failure.Refused},
		{ErrDraining, "TASK_OPERATION_IN_PROGRESS", failure.Refused},
		{ErrUnconfirmed, "TASK_STATE_UNCONFIRMED", failure.Unknown},
	} {
		if c.err.Code() != c.code || failure.Of(c.err) != c.kind {
			t.Fatal(c.code, c.err.Code(), failure.Of(c.err))
		}
	}
}
