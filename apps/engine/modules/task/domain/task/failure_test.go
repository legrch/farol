package task

import (
	"errors"
	"testing"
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
		{ErrInvalid, "TASK_RUNTIME_INPUT_INVALID"},
		{ErrIdentity, "TASK_RUNTIME_IDENTITY_MISMATCH"},
		{ErrUnknown, "TASK_RUNTIME_OUTCOME_UNKNOWN"},
		{ErrUnsupported, "TASK_RUNTIME_CAPABILITY_UNAVAILABLE"},
		{ErrState, "TASK_RUNTIME_UNAVAILABLE"},
		{errors.New("private"), "TASK_RUNTIME_UNAVAILABLE"},
		{errors.Join(errors.New("private"), ErrUnknown), "TASK_RUNTIME_OUTCOME_UNKNOWN"},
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
		{RuntimeFailure(ErrUnavailable), true},
		{RuntimeFailure(ErrIdentity), true},
		{Refuse("TASK_RUNTIME_INPUT_INVALID"), true},
		{RuntimeFailure(ErrUnknown), false},
	} {
		refusal, ok := c.err.(interface{ Refused() bool })
		if !ok || refusal.Refused() != c.want {
			t.Fatal(c.err, "told", !c.want)
		}
	}
}
