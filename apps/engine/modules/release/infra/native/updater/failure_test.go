package updater

import (
	"context"
	"errors"
	"fmt"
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

type deadlineContext struct {
	context.Context
	deadline time.Time
}

func (c deadlineContext) Deadline() (time.Time, bool) { return c.deadline, true }

func TestUpdaterBoundEnforcesTheFixedBound(t *testing.T) {
	now := time.Unix(1000, 0)
	clock := func() time.Time { return now }
	ctx := context.Background()
	if err := bound(ctx, now.Add(time.Second), clock); err != nil {
		t.Fatal(err)
	}
	//nolint:staticcheck // A nil context is the refused input.
	if err := bound(nil, now.Add(time.Second), clock); err == nil || updaterUncertain(t, err) {
		t.Fatalf("nil context %v", err)
	}
	if err := bound(ctx, time.Time{}, clock); err == nil || updaterUncertain(t, err) {
		t.Fatalf("zero bound %v", err)
	}
	if err := bound(ctx, now, clock); !errors.Is(err, context.DeadlineExceeded) || updaterUncertain(t, err) {
		t.Fatalf("elapsed bound %v", err)
	}
	// A context deadline that already passed is late even when its timer lags.
	if err := bound(deadlineContext{ctx, now}, now.Add(time.Second), clock); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("lagging deadline %v", err)
	}
	canceled, cancel := context.WithCancelCause(ctx)
	cause := errors.New("private cause")
	cancel(cause)
	if err := bound(canceled, now.Add(time.Second), clock); !errors.Is(err, context.Canceled) || !errors.Is(err, cause) || !updaterUncertain(t, err) {
		t.Fatalf("canceled %v", err)
	}
	calls := 0
	_ = bound(deadlineContext{ctx, now.Add(time.Hour)}, now.Add(time.Second), func() time.Time { calls++; return now })
	if calls != 2 {
		t.Fatalf("the bound and the deadline each read the clock: %d reads", calls)
	}
}
