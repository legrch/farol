package process

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

func TestBoundaryKeepsOnlyClosedFailures(t *testing.T) {
	denied := authority.Fail("AUTHORITY_EXPIRED", "task-grant")
	local := &process.Failure{Code: "PROCESS_HANDLE_MISMATCH"}
	if Boundary(local) != error(local) || Boundary(denied) != error(denied) {
		t.Fatal("closed failure was replaced")
	}
	for _, err := range []error{errors.New("raw /private"), authority.Fail("lower_case", "x"), nil} {
		if f := failureOf(t, Boundary(err)); f.Code != "PROCESS_UNAVAILABLE" || !f.Unknown {
			t.Fatal("open error became a closed failure", err)
		}
	}
	if f := failureOf(t, engine(denied)); f.Code != "AUTHORITY_EXPIRED" || f.Unknown {
		t.Fatal("engine authority refusal lost its code or became unknown")
	}
}

func TestValidCodeIsUpperSnakeWithinBound(t *testing.T) {
	long := make([]byte, 121)
	for i := range long {
		long[i] = 'A'
	}
	for value, want := range map[string]bool{"PROCESS_X1": true, "A": true, "": false, "1A": false, "_A": false, "a": false, string(long): false, string(long[:120]): true} {
		if validCode(value) != want {
			t.Fatal("code validity changed", value)
		}
	}
}
