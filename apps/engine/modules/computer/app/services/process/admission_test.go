package process

import (
	"context"
	"errors"
	"strings"
	"testing"

	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

func TestRevocationGenerationAndClockExpiryBeforeEffect(t *testing.T) {
	for _, mode := range []string{"revoked", "generation", "expiry", "reserve-revoke", "final-guard-revoke"} {
		t.Run(mode, func(t *testing.T) {
			s, c, e, r, p := setup(t)
			switch mode {
			case "revoked":
				e.revoked = true
			case "generation":
				e.a.Generation++
			case "expiry":
				c.now = e.deadline
			case "reserve-revoke":
				r.before = func() { e.revoked = true }
			case "final-guard-revoke":
				p.before = func() { e.revoked = true }
			}
			if out, err := s.Dispatch(context.Background(), DispatchCommand{"operation"}); err == nil || out != nil {
				t.Fatal("accepted stale authority")
			}
			if mode != "final-guard-revoke" && p.calls != 0 {
				t.Fatal("native attempt after denial")
			}
			if _, err := s.Dispatch(context.Background(), DispatchCommand{"operation"}); err == nil {
				t.Fatal("refusal reset")
			}
			if p.calls > 1 {
				t.Fatal("retried final guard")
			}
		})
	}
}

func TestCurrentOwnerContractFailuresDoNotDiscloseOrExecute(t *testing.T) {
	for _, mode := range []string{"twice", "zero", "raw-error"} {
		t.Run(mode, func(t *testing.T) {
			s, _, e, _, p := setup(t)
			if mode == "twice" {
				e.count = 2
			} else if mode == "zero" {
				e.count = -1
			} else {
				e.rawError = errors.New("private owner unavailable")
			}
			out, err := s.Dispatch(context.Background(), DispatchCommand{"operation"})
			if out != nil || err == nil || p.calls != 0 {
				t.Fatal("owner failure accepted")
			}
			if strings.Contains(err.Error(), "private") {
				t.Fatal("raw error leaked")
			}
		})
	}
}

func TestCurrentProfileMismatchRefusesBeforeReservationAndDisclosures(t *testing.T) {
	s, _, _, reservations, prepared := setup(t)
	policy := &policyPrepared{prepared: prepared}
	s.prepared = policy
	if _, err := s.Dispatch(context.Background(), DispatchCommand{"operation"}); err == nil || reservations.calls != 0 || prepared.calls != 0 || policy.checks != 1 {
		t.Fatal("profile mismatch reached reservation/spawn", err)
	}
	// A separately admitted CPU fixture uses the same pure binding before native
	// dispatch and result disclosure. A changed profile cannot leak retained data.
	s, _, _, reservations, prepared = setup(t)
	policy = &policyPrepared{prepared: prepared, matches: true}
	s.prepared = policy
	out, err := s.Dispatch(context.Background(), DispatchCommand{"operation"})
	if err != nil || reservations.calls != 1 || prepared.calls != 1 {
		t.Fatal("valid CPU profile correlation refused", err)
	}
	policy.matches = false
	if _, err := s.Output(context.Background(), OutputCommand{Handle: out.Handle}); err == nil {
		t.Fatal("changed profile disclosed output")
	}
}

func TestBoundaryPreservesClosedNativeRefusalReasons(t *testing.T) {
	for _, reason := range []processdomain.NativeRefusalReason{
		processdomain.RefusalAdmissionPolicy, processdomain.RefusalConfinementPolicy, processdomain.RefusalExecutableIntegrity,
		processdomain.RefusalWorkspaceRootIdentity, processdomain.RefusalCwdFence, processdomain.RefusalDirectoryPolicy,
		processdomain.RefusalFilesystemPolicy, processdomain.RefusalRuntimeIntegrity, processdomain.RefusalHelperPreflight, processdomain.RefusalUnclassified,
	} {
		t.Run(string(reason), func(t *testing.T) {
			var got *processdomain.Failure
			if !errors.As(boundary(&processdomain.NativeFailure{Reason: reason}), &got) || got.Code != "PROCESS_NATIVE_REFUSED" || got.Unknown || got.NativeRefusalReason != reason {
				t.Fatalf("reason lost: %#v", got)
			}
		})
	}
}
func TestBoundaryDoesNotDiscloseUnknownReasonOrReclassifyUnknownEffect(t *testing.T) {
	for _, reason := range []processdomain.NativeRefusalReason{"", "future_reason", "/outside/private token=fixture"} {
		var got *processdomain.Failure
		errors.As(boundary(&processdomain.NativeFailure{Reason: reason}), &got)
		if got.NativeRefusalReason != processdomain.RefusalUnclassified {
			t.Fatalf("untrusted reason escaped: %#v", got)
		}
		errors.As(boundary(&processdomain.NativeFailure{Reason: reason, Unknown: true}), &got)
		if got.Code != "PROCESS_OUTCOME_UNKNOWN" || !got.Unknown || got.NativeRefusalReason != "" {
			t.Fatalf("unknown effect changed: %#v", got)
		}
	}
}
