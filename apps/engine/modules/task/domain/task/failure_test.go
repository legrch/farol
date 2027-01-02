package task

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
)

func wantFailure(t *testing.T, err error, code string) {
	t.Helper()
	var classified *domain.TaskFailure
	if !errors.As(err, &classified) || classified.Code != code || err.Error() != code {
		t.Fatalf("failure %v, want %s", err, code)
	}
}

func TestRuntimeFailureCodesStayExact(t *testing.T) {
	for _, c := range []struct {
		err  error
		code string
	}{
		{domain.ErrInvalid, "TASK_RUNTIME_INPUT_INVALID"},
		{domain.ErrIdentity, "TASK_RUNTIME_IDENTITY_MISMATCH"},
		{domain.ErrUnknown, "TASK_RUNTIME_OUTCOME_UNKNOWN"},
		{domain.ErrUnsupported, "TASK_RUNTIME_CAPABILITY_UNAVAILABLE"},
		{domain.ErrState, "TASK_RUNTIME_UNAVAILABLE"},
		{errors.New("private"), "TASK_RUNTIME_UNAVAILABLE"},
		{errors.Join(errors.New("private"), domain.ErrUnknown), "TASK_RUNTIME_OUTCOME_UNKNOWN"},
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
		{RuntimeFailure(domain.ErrUnavailable), true},
		{RuntimeFailure(domain.ErrIdentity), true},
		{Refuse("TASK_RUNTIME_INPUT_INVALID"), true},
		{RuntimeFailure(domain.ErrUnknown), false},
	} {
		refusal, ok := c.err.(interface {
			Refused() bool
		})
		if !ok || refusal.Refused() != c.want {
			t.Fatal(c.err, "told", !c.want)
		}
	}
}
