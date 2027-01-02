package evidence

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
)

func TestAFailureKeepsItsClass(t *testing.T) {
	for _, each := range []struct {
		err    error
		status string
		code   string
	}{
		{failure.New(failure.Refused, "SUPPORT_EXPORT_TOO_LARGE"), "refused", "SUPPORT_EXPORT_TOO_LARGE"},
		{failure.New(failure.Refused, "SUPPORT_EXPORT_UNSAFE"), "refused", "SUPPORT_EXPORT_UNSAFE"},
		{failure.New(failure.Unknown, codeUnknown), "unknown", codeUnknown},
		{errors.New("/private/path"), "unknown", codeUnknown},
	} {
		status, code, data := call(t, served(t, &publisher{err: each.err}, once()), "operation-1", body(nil))
		if status != each.status || code != each.code || data != "" {
			t.Fatal(each.err, status, code, data)
		}
	}
}
