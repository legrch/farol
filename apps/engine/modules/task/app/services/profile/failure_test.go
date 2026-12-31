package profile

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func wantFailure(t *testing.T, err error, code string) {
	t.Helper()
	var classified *failure
	if !errors.As(err, &classified) || classified.Code != code || err.Error() != code {
		t.Fatalf("failure %v, want %s", err, code)
	}
}

func TestRuntimeFailureCodesStayExact(t *testing.T) {
	for _, c := range []struct {
		err  error
		code string
	}{
		{task.ErrInvalid, "TASK_RUNTIME_INPUT_INVALID"},
		{task.ErrIdentity, "TASK_RUNTIME_IDENTITY_MISMATCH"},
		{task.ErrUnknown, "TASK_RUNTIME_OUTCOME_UNKNOWN"},
		{task.ErrUnsupported, "TASK_RUNTIME_CAPABILITY_UNAVAILABLE"},
		{task.ErrState, "TASK_RUNTIME_UNAVAILABLE"},
		{errors.New("private"), "TASK_RUNTIME_UNAVAILABLE"},
		{errors.Join(errors.New("private"), task.ErrUnknown), "TASK_RUNTIME_OUTCOME_UNKNOWN"},
	} {
		wantFailure(t, RuntimeFailure(c.err), c.code)
	}
}

func TestRefuseIsTheCompositionRefusal(t *testing.T) {
	wantFailure(t, Refuse("TASK_RUNTIME_UNAVAILABLE"), "TASK_RUNTIME_UNAVAILABLE")
}

// Every code but the unknown outcome is a plain refusal.
func TestAFailureSaysWhetherItIsAPlainRefusal(t *testing.T) {
	for _, c := range []struct {
		err  error
		want bool
	}{
		{RuntimeFailure(task.ErrUnavailable), true},
		{RuntimeFailure(task.ErrIdentity), true},
		{Refuse("TASK_RUNTIME_INPUT_INVALID"), true},
		{RuntimeFailure(task.ErrUnknown), false},
	} {
		refusal, ok := c.err.(interface{ Refused() bool })
		if !ok || refusal.Refused() != c.want {
			t.Fatal(c.err, "told", !c.want)
		}
	}
}
