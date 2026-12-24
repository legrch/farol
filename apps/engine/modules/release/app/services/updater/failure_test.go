package updater

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	executionapp "github.com/legrch/farol/apps/engine/modules/release/app/services/execution"
	inputapp "github.com/legrch/farol/apps/engine/modules/release/app/services/input"
	protocolapp "github.com/legrch/farol/apps/engine/modules/release/app/services/protocol"
	"github.com/legrch/farol/apps/engine/modules/release/app/services/recovery"
	"github.com/legrch/farol/apps/engine/modules/release/app/services/wait"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	updaterdomain "github.com/legrch/farol/apps/engine/modules/release/domain/updater"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/channel"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/handoff"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/lock"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/route"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/slot"
)

// join is nil without a cause and passes a single sent refusal unchanged;
// any other cause beside it makes the outcome unknown.
func TestJoinPassesOnlyALoneSentRefusal(t *testing.T) {
	if join(true) != nil || join(true, nil, nil) != nil {
		t.Fatal("join without a cause")
	}
	sent := &refused{operationID: strings.Repeat("1", 32), phase: "refused", code: "digest"}
	if got := join(true, nil, sent, nil); got != sent {
		t.Fatalf("a lone sent refusal was wrapped: %#v", got)
	}
	cleanup := errors.New("private cleanup")
	got := join(false, sent, cleanup)
	var f *updaterdomain.Failure
	if !errors.As(got, &f) || !f.Uncertain() || !errors.Is(got, cleanup) {
		t.Fatalf("a refusal beside a cleanup failure was not unknown: %#v", got)
	}
	var typedNil *refused
	if got = join(false, typedNil); got == error(typedNil) {
		t.Fatal("a typed-nil refusal passed unchanged")
	}
	record := &refusalRecord{phase: "refused", code: "digest"}
	if !errors.As(join(false, record), &f) || !f.Uncertain() {
		t.Fatal("an unsent refusal record is certain")
	}
}

// A panic becomes an unknown failure whose public text is fixed and whose
// error cause stays reachable.
func TestCallContainsPanics(t *testing.T) {
	cause := errors.New("private-panic /never-in-public-text")
	err := call(func() error { panic(cause) })
	var f *updaterdomain.Failure
	if !errors.As(err, &f) || !f.Uncertain() || !errors.Is(err, cause) || strings.Contains(err.Error(), "private") {
		t.Fatalf("panic not contained: %#v", err)
	}
	err = call(func() error { panic("text") })
	var p *panicked
	if !errors.As(err, &p) || p.Error() != "release_closed_helper_callback_panicked" || p.Unwrap() != nil {
		t.Fatalf("a non-error panic: %#v", err)
	}
	plain := errors.New("plain")
	if call(func() error { return plain }) != plain || call(func() error { return nil }) != nil {
		t.Fatal("call changed a returned value")
	}
	if fail(false).Error() != "release_closed_helper_refused_or_unknown" {
		t.Fatal("outer text")
	}
}

func TestUpdaterLogCodePrefersTheExecutionOwner(t *testing.T) {
	execution := &executionapp.Failure{Phase: "refused", Code: "operation_exists"}
	native := &release.HelperRecoveryFailure{Phase: "refused", Code: "digest"}
	var typedNil *executionapp.Failure
	for _, tc := range []struct {
		err  error
		want string
	}{
		{nil, "helper_failed"},
		{errors.New("private"), "helper_failed"},
		{typedNil, "helper_failed"},
		{execution, "operation_exists"},
		{native, "digest"},
		{fail(true, execution), "operation_exists"},
		{fail(true, errors.New("private"), native), "digest"},
		{errors.Join(native, execution), "operation_exists"},
		{&recovery.Failure{Phase: "refused", Code: "recovery_pair"}, "helper_failed"},
		{&executionapp.Failure{Phase: "refused", Code: "", Cause: native}, ""},
	} {
		if got := logCode(tc.err); got != tc.want {
			t.Fatalf("logCode(%v) = %q, want %q", tc.err, got, tc.want)
		}
	}
}

func updaterUncertain(t *testing.T, err error) bool {
	t.Helper()
	var f *updaterdomain.Failure
	if !errors.As(err, &f) || f == nil {
		t.Fatalf("not an updater failure: %#v", err)
	}
	if err.Error() != "release_closed_helper_refused_or_unknown" {
		t.Fatalf("outer text %q", err)
	}
	return f.Uncertain()
}

// matching satisfies errors.Is for a sentinel without being it.
type matching struct{ target error }

func (matching) Error() string          { return "matching" }
func (m matching) Is(target error) bool { return target == m.target }

type opaqueChain struct{ cause error }

func (o opaqueChain) Error() string { return "opaque" }
func (o opaqueChain) Unwrap() error { return o.cause }

// The updater's certainty rule, arm for arm the former boot walker: every
// classified owner answers for itself, its causes are still walked, opaque
// wrappers, foreign errors and typed nils are uncertain, and only the two
// context sentinels stay certain on their own.
func TestUpdaterFailClassifiesEveryOwner(t *testing.T) {
	var (
		nilFailure   *updaterdomain.Failure
		nilProbe     *release.ProcessProbeFailure
		nilRecovery  *release.HelperRecoveryFailure
		nilChannels  *channel.Failure
		nilLocks     *lock.Failure
		nilHandoff   *handoff.Failure
		nilRoutes    *route.Error
		nilSlot      *slot.VerificationFailure
		nilExecution *executionapp.Failure
		nilApp       *recovery.Failure
		nilWait      *wait.Failure
		nilInput     *inputapp.Failure
		nilProtocol  *protocolapp.Failure
	)
	cyclic := &executionapp.Failure{Code: "input"}
	cyclic.Cause = cyclic
	certainFailure := fail(false)
	uncertainFailure := fail(true)
	for _, c := range []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"canceled", context.Canceled, false},
		{"deadline", context.DeadlineExceeded, false},
		{"foreign", errors.New("x"), true},
		{"wrapped-canceled", fmt.Errorf("w: %w", context.Canceled), true},
		{"joined-canceled", errors.Join(context.Canceled), true},
		{"opaque-chain", opaqueChain{context.Canceled}, true},
		{"wrapped-deadline", fmt.Errorf("w: %w", context.DeadlineExceeded), true},
		{"joined-deadline", errors.Join(context.DeadlineExceeded), true},
		{"matches-canceled", matching{context.Canceled}, true},
		{"matches-deadline", matching{context.DeadlineExceeded}, true},
		{"cyclic", cyclic, true},
		{"failure-certain", certainFailure, false},
		{"failure-uncertain", uncertainFailure, true},
		{"failure-typed-nil", nilFailure, true},
		{"failure-cause", fail(false, errors.New("x")), true},
		{"probe-unknown", &release.ProcessProbeFailure{Kind: release.ProcessProbeUnknown}, false},
		{"probe-input", &release.ProcessProbeFailure{Kind: release.ProcessProbeInput}, false},
		{"probe-canceled", &release.ProcessProbeFailure{Kind: release.ProcessProbeCanceled}, true},
		{"probe-cleanup", &release.ProcessProbeFailure{Kind: release.ProcessProbeCleanupUnknown}, true},
		{"probe-typed-nil", nilProbe, true},
		{"recovery-port", &release.HelperRecoveryFailure{Code: "digest"}, false},
		{"recovery-port-internal", &release.HelperRecoveryFailure{Code: "digest", Internal: true}, true},
		{"recovery-port-uncertain", &release.HelperRecoveryFailure{Code: "digest", Uncertain: true}, true},
		{"recovery-port-cause", &release.HelperRecoveryFailure{Code: "digest", Cause: errors.New("x")}, true},
		{"recovery-port-canceled", &release.HelperRecoveryFailure{Code: "digest", Cause: context.Canceled}, false},
		{"recovery-port-typed-nil", nilRecovery, true},
		{"channels", &channel.Failure{Code: "helper_channels_input"}, false},
		{"channels-uncertain", &channel.Failure{Uncertain: true}, true},
		{"channels-cleanup", &channel.Failure{CleanupUnconfirmed: true}, true},
		{"channels-typed-nil", nilChannels, true},
		{"locks", &lock.Failure{Code: "update_busy"}, false},
		{"locks-internal", &lock.Failure{Code: "update_busy", Internal: true}, true},
		{"locks-uncertain", &lock.Failure{Code: "update_busy", Uncertain: true}, true},
		{"locks-typed-nil", nilLocks, true},
		{"handoff", &handoff.Failure{Code: handoff.ErrProcessRunning}, false},
		{"handoff-internal", &handoff.Failure{Code: handoff.ErrProcessRunning, Internal: true}, true},
		{"handoff-uncertain", &handoff.Failure{Code: handoff.ErrProcessRunning, Uncertain: true}, true},
		{"handoff-typed-nil", nilHandoff, true},
		{"handoff-code", handoff.ErrQuitStale, false},
		{"routes", &route.Error{Code: route.CodeMissing}, false},
		{"routes-internal", &route.Error{Code: route.CodeMissing, Internal: true}, true},
		{"routes-typed-nil", nilRoutes, true},
		{"slot", &slot.VerificationFailure{Code: "slot_binding_changed"}, false},
		{"slot-internal", &slot.VerificationFailure{Code: "slot_binding_changed", Internal: true}, true},
		{"slot-typed-nil", nilSlot, true},
		{"execution", &executionapp.Failure{Code: "input"}, false},
		{"execution-internal", &executionapp.Failure{Code: "input", Internal: true}, true},
		{"execution-uncertain", &executionapp.Failure{Code: "input", Uncertain: true}, true},
		{"execution-cause", &executionapp.Failure{Code: "input", Cause: errors.New("x")}, true},
		{"execution-typed-nil", nilExecution, true},
		{"recovery", &recovery.Failure{Code: "recovery_pair"}, false},
		{"recovery-internal", &recovery.Failure{Code: "recovery_pair", Internal: true}, true},
		{"recovery-uncertain", &recovery.Failure{Code: "recovery_pair", Uncertain: true}, true},
		{"recovery-typed-nil", nilApp, true},
		{"wait", &wait.Failure{Code: "process_identity"}, false},
		{"wait-uncertain", &wait.Failure{Code: "process_identity", Uncertain: true}, true},
		{"wait-typed-nil", nilWait, true},
		{"input", &inputapp.Failure{Code: "input"}, false},
		{"input-typed-nil", nilInput, true},
		{"protocol", &protocolapp.Failure{Code: "input"}, false},
		{"protocol-internal", &protocolapp.Failure{Code: "internal", Internal: true}, false},
		{"protocol-typed-nil", nilProtocol, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := updaterUncertain(t, fail(false, c.err)); got != c.want {
				t.Fatalf("uncertain %v, want %v", got, c.want)
			}
			// A caller's uncertainty is never lowered by a certain cause.
			if !updaterUncertain(t, fail(true, c.err)) {
				t.Fatal("uncertainty lowered")
			}
			if c.err != nil && !errors.Is(fail(false, c.err), c.err) {
				t.Fatal("cause lost")
			}
		})
	}
}

// A graph larger than the walk budget, or one that cannot fit, is uncertain.
func TestUpdaterFailBoundsTheWalk(t *testing.T) {
	certain := make([]error, 127)
	for i := range certain {
		certain[i] = context.Canceled
	}
	if updaterUncertain(t, fail(false, certain...)) {
		t.Fatal("127 certain causes are uncertain")
	}
	if !updaterUncertain(t, fail(false, append(certain, context.Canceled, context.Canceled)...)) {
		t.Fatal("an oversized walk stayed certain")
	}
	deep := error(context.Canceled)
	for range 200 {
		deep = &executionapp.Failure{Code: "input", Cause: deep}
	}
	if !updaterUncertain(t, fail(false, deep)) {
		t.Fatal("a deep chain stayed certain")
	}
}

func TestUpdaterJoinIsNilWithoutACause(t *testing.T) {
	if join(true) != nil || join(true, nil, nil) != nil {
		t.Fatal("join without a cause")
	}
	single := &executionapp.Failure{Code: "input"}
	err := join(false, nil, single)
	if updaterUncertain(t, err) || !errors.Is(err, single) {
		t.Fatalf("single cause %#v", err)
	}
	if !updaterUncertain(t, join(true, single)) {
		t.Fatal("caller uncertainty lost")
	}
}

// selfCaused is its own cause: a walk that follows it never ends by itself.
type selfCaused struct{}

func (*selfCaused) Error() string   { return "self caused" }
func (c *selfCaused) Unwrap() error { return c }

// The log code is read within the classifier's budget. An answer already found
// stands; an unread rest answers helper_failed.
func TestUpdaterLogCodeBoundsTheWalk(t *testing.T) {
	execution := &executionapp.Failure{Phase: "refused", Code: "operation_exists"}
	native := &release.HelperRecoveryFailure{Phase: "refused", Code: "digest"}
	many := make([]error, 127)
	for i := range many {
		many[i] = context.Canceled
	}
	for _, c := range []struct {
		name string
		err  error
		want string
	}{
		{"cycle", &selfCaused{}, "helper_failed"},
		{"execution before a cycle", errors.Join(execution, &selfCaused{}), "operation_exists"},
		{"recovery before a cycle", errors.Join(native, &selfCaused{}), "helper_failed"},
		{"execution behind a cycle", errors.Join(&selfCaused{}, execution), "helper_failed"},
		{"last node within the budget", errors.Join(append(many[:126:126], execution)...), "operation_exists"},
		{"first node beyond the budget", errors.Join(append(many[:127:127], execution)...), "helper_failed"},
		{"recovery beyond the budget", errors.Join(append([]error{native}, many...)...), "helper_failed"},
	} {
		t.Run(c.name, func(t *testing.T) {
			done := make(chan string, 1)
			go func() { done <- logCode(c.err) }()
			select {
			case got := <-done:
				if got != c.want {
					t.Fatalf("logCode = %q, want %q", got, c.want)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("the failure walk did not end")
			}
		})
	}
}

// A typed-nil cause is never unwrapped, and the codes beside it still answer.
func TestUpdaterLogCodeSkipsTypedNilCauses(t *testing.T) {
	var typedNil *updaterdomain.Failure
	var hollow *panicked
	execution := &executionapp.Failure{Phase: "refused", Code: "operation_exists"}
	native := &release.HelperRecoveryFailure{Phase: "refused", Code: "digest"}
	for _, c := range []struct {
		err  error
		want string
	}{
		{typedNil, "helper_failed"},
		{errors.Join(typedNil, execution), "operation_exists"},
		{errors.Join(typedNil, native), "digest"},
		{errors.Join(hollow, native), "digest"},
	} {
		if got := logCode(c.err); got != c.want {
			t.Fatalf("logCode = %q, want %q", got, c.want)
		}
	}
}
