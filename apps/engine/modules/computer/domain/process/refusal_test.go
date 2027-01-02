package process

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestRefusalReasonsAreClosed(t *testing.T) {
	for _, reason := range []domain.NativeRefusalReason{domain.RefusalAdmissionPolicy, domain.RefusalConfinementPolicy, domain.RefusalExecutableIntegrity, domain.RefusalWorkspaceRootIdentity,
		domain.RefusalCwdFence, domain.RefusalDirectoryPolicy, domain.RefusalFilesystemPolicy, domain.RefusalRuntimeIntegrity, domain.RefusalHelperPreflight, domain.RefusalUnclassified} {
		if !reason.Valid() || domain.ParseNativeRefusalReason(string(reason)) != reason {
			t.Error(reason)
		}
	}
	for _, value := range []string{"", "future_reason", "/outside/private token=fixture"} {
		if domain.NativeRefusalReason(value).Valid() || domain.ParseNativeRefusalReason(value) != domain.RefusalUnclassified {
			t.Error("guessed", value)
		}
	}
	if (&domain.NativeFailure{Reason: "/outside/private"}).Error() != "PROCESS_NATIVE_UNAVAILABLE" {
		t.Error("the message carries the reason")
	}
}

func TestBoundaryKeepsOnlyClosedFailures(t *testing.T) {
	denied := authority.Fail("AUTHORITY_EXPIRED", "task-grant")
	local := &domain.ProcessFailure{Code: "PROCESS_HANDLE_MISMATCH"}
	if Classify(local) != error(local) || Classify(denied) != error(denied) {
		t.Fatal("closed failure was replaced")
	}
	for _, err := range []error{errors.New("raw /private"), authority.Fail("lower_case", "x"), nil} {
		if f := refused(t, Classify(err)); f.Code != "PROCESS_UNAVAILABLE" || !f.Unknown {
			t.Fatal("open error became a closed failure", err)
		}
	}
	if f := refused(t, Refused(denied)); f.Code != "AUTHORITY_EXPIRED" || f.Unknown {
		t.Fatal("engine authority refusal lost its code or became unknown")
	}
}

func TestValidCodeIsUpperSnakeWithinBound(t *testing.T) {
	long := make([]byte, 121)
	for i := range long {
		long[i] = 'A'
	}
	for value, want := range map[string]bool{
		"PROCESS_X1":       true,
		"A":                true,
		"":                 false,
		"1A":               false,
		"_A":               false,
		"a":                false,
		string(long):       false,
		string(long[:120]): true,
	} {
		if validCode(value) != want {
			t.Fatal("code validity changed", value)
		}
	}
}

func TestPreparationKeepsOnlyClosedFactsOnce(t *testing.T) {
	for name, tc := range map[string]struct {
		err     error
		code    string
		unknown bool
	}{
		"wrapped-policy": {fmt.Errorf("token /private: %w", &domain.ProcessFailure{Code: "PROCESS_PREPARATION_POLICY_MISMATCH"}), "PROCESS_PREPARATION_POLICY_MISMATCH", false},
		"deadline":       {fmt.Errorf("x: %w", context.DeadlineExceeded), "PROCESS_PREPARATION_DEADLINE", false},
		"cancelled":      {context.Canceled, "PROCESS_CANCELLED", false},
		"authority":      {authority.Fail("AUTHORITY_COMPUTER_MISMATCH", "/private"), "AUTHORITY_COMPUTER_MISMATCH", false},
		"native-unknown": {&domain.NativeFailure{
			Unknown:               true,
			FilesystemUnsupported: true,
		}, "PROCESS_OUTCOME_UNKNOWN", true},
		"native-fs":   {&domain.NativeFailure{FilesystemUnsupported: true}, "PROCESS_FILESYSTEM_UNSUPPORTED", false},
		"raw":         {errors.New("command=private"), "PROCESS_PREPARATION_UNAVAILABLE", false},
		"secret-code": {&domain.ProcessFailure{Code: "SECRET_TOKEN"}, "PROCESS_PREPARATION_UNAVAILABLE", false},
		"secret-unknown": {&domain.ProcessFailure{
			Code:    "SECRET_TOKEN",
			Unknown: true,
		}, "PROCESS_OUTCOME_UNKNOWN", true},
	} {
		once := Preparation(tc.err, context.DeadlineExceeded, context.Canceled)
		f := refused(t, once)
		if f.Code != tc.code || f.Unknown != tc.unknown {
			t.Fatal(name, f)
		}
		if twice := refused(t, Preparation(once, context.DeadlineExceeded, context.Canceled)); *twice != *f {
			t.Fatal(name, "classifying twice changed the failure")
		}
	}
	reason := refused(t, Preparation(&domain.ProcessFailure{
		Code:                "PROCESS_NATIVE_REFUSED",
		NativeRefusalReason: "cwd_fence",
	}, context.DeadlineExceeded, context.Canceled))
	if reason.NativeRefusalReason != "cwd_fence" {
		t.Fatal("native refusal reason lost")
	}
}

// refused is the process failure an error must carry.
func refused(t *testing.T, err error) *domain.ProcessFailure {
	t.Helper()
	var failure *domain.ProcessFailure
	if !errors.As(err, &failure) {
		t.Fatalf("not a process failure: %v", err)
	}
	return failure
}
