package port_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/legrch/farol/modules/release/app/port"
	executionapp "github.com/legrch/farol/modules/release/app/services/execution"
	inputapp "github.com/legrch/farol/modules/release/app/services/helperinput"
	protocolapp "github.com/legrch/farol/modules/release/app/services/helperprotocol"
	"github.com/legrch/farol/modules/release/app/services/helperrecovery"
	"github.com/legrch/farol/modules/release/app/services/processwait"
	"github.com/legrch/farol/modules/release/infra/native/handoff"
	"github.com/legrch/farol/modules/release/infra/native/helperchannels"
	"github.com/legrch/farol/modules/release/infra/native/helperlocks"
	"github.com/legrch/farol/modules/release/infra/native/helperroutes"
	"github.com/legrch/farol/modules/release/infra/native/slotbinding"
)

func updaterUncertain(t *testing.T, err error) bool {
	t.Helper()
	var f *port.UpdaterFailure
	if !errors.As(err, &f) || f == nil {
		t.Fatalf("not an updater failure: %#v", err)
	}
	if err.Error() != "release_closed_helper_refused_or_unknown" {
		t.Fatalf("outer text %q", err)
	}
	return f.Uncertain()
}

type opaqueChain struct{ cause error }

func (o opaqueChain) Error() string { return "opaque" }
func (o opaqueChain) Unwrap() error { return o.cause }

// The updater's certainty rule, arm for arm the former boot walker: every
// classified owner answers for itself, its causes are still walked, opaque
// wrappers, foreign errors and typed nils are uncertain, and only the two
// context sentinels stay certain on their own.
func TestUpdaterFailClassifiesEveryOwner(t *testing.T) {
	var (
		nilFailure   *port.UpdaterFailure
		nilProbe     *port.ProcessProbeFailure
		nilRecovery  *port.HelperRecoveryFailure
		nilChannels  *helperchannels.Failure
		nilLocks     *helperlocks.Failure
		nilHandoff   *handoff.Failure
		nilRoutes    *helperroutes.Error
		nilSlot      *slotbinding.VerificationFailure
		nilExecution *executionapp.Failure
		nilApp       *helperrecovery.Failure
		nilWait      *processwait.Failure
		nilInput     *inputapp.Failure
		nilProtocol  *protocolapp.Failure
	)
	certainFailure := port.UpdaterFail(false)
	uncertainFailure := port.UpdaterFail(true)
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
		{"failure-certain", certainFailure, false},
		{"failure-uncertain", uncertainFailure, true},
		{"failure-typed-nil", nilFailure, true},
		{"failure-cause", port.UpdaterFail(false, errors.New("x")), true},
		{"probe-unknown", &port.ProcessProbeFailure{Kind: port.ProcessProbeUnknown}, false},
		{"probe-input", &port.ProcessProbeFailure{Kind: port.ProcessProbeInput}, false},
		{"probe-canceled", &port.ProcessProbeFailure{Kind: port.ProcessProbeCanceled}, true},
		{"probe-cleanup", &port.ProcessProbeFailure{Kind: port.ProcessProbeCleanupUnknown}, true},
		{"probe-typed-nil", nilProbe, true},
		{"recovery-port", &port.HelperRecoveryFailure{Code: "digest"}, false},
		{"recovery-port-internal", &port.HelperRecoveryFailure{Code: "digest", Internal: true}, true},
		{"recovery-port-uncertain", &port.HelperRecoveryFailure{Code: "digest", Uncertain: true}, true},
		{"recovery-port-cause", &port.HelperRecoveryFailure{Code: "digest", Cause: errors.New("x")}, true},
		{"recovery-port-canceled", &port.HelperRecoveryFailure{Code: "digest", Cause: context.Canceled}, false},
		{"recovery-port-typed-nil", nilRecovery, true},
		{"channels", &helperchannels.Failure{Code: "helper_channels_input"}, false},
		{"channels-uncertain", &helperchannels.Failure{Uncertain: true}, true},
		{"channels-cleanup", &helperchannels.Failure{CleanupUnconfirmed: true}, true},
		{"channels-typed-nil", nilChannels, true},
		{"locks", &helperlocks.Failure{Code: "update_busy"}, false},
		{"locks-internal", &helperlocks.Failure{Code: "update_busy", Internal: true}, true},
		{"locks-uncertain", &helperlocks.Failure{Code: "update_busy", Uncertain: true}, true},
		{"locks-typed-nil", nilLocks, true},
		{"handoff", &handoff.Failure{Code: handoff.ErrProcessRunning}, false},
		{"handoff-internal", &handoff.Failure{Code: handoff.ErrProcessRunning, Internal: true}, true},
		{"handoff-uncertain", &handoff.Failure{Code: handoff.ErrProcessRunning, Uncertain: true}, true},
		{"handoff-typed-nil", nilHandoff, true},
		{"handoff-code", handoff.ErrQuitStale, false},
		{"routes", &helperroutes.Error{Code: helperroutes.CodeMissing}, false},
		{"routes-internal", &helperroutes.Error{Code: helperroutes.CodeMissing, Internal: true}, true},
		{"routes-typed-nil", nilRoutes, true},
		{"slot", &slotbinding.VerificationFailure{Code: "slot_binding_changed"}, false},
		{"slot-internal", &slotbinding.VerificationFailure{Code: "slot_binding_changed", Internal: true}, true},
		{"slot-typed-nil", nilSlot, true},
		{"execution", &executionapp.Failure{Code: "input"}, false},
		{"execution-internal", &executionapp.Failure{Code: "input", Internal: true}, true},
		{"execution-uncertain", &executionapp.Failure{Code: "input", Uncertain: true}, true},
		{"execution-cause", &executionapp.Failure{Code: "input", Cause: errors.New("x")}, true},
		{"execution-typed-nil", nilExecution, true},
		{"recovery", &helperrecovery.Failure{Code: "recovery_pair"}, false},
		{"recovery-internal", &helperrecovery.Failure{Code: "recovery_pair", Internal: true}, true},
		{"recovery-uncertain", &helperrecovery.Failure{Code: "recovery_pair", Uncertain: true}, true},
		{"recovery-typed-nil", nilApp, true},
		{"wait", &processwait.Failure{Code: "process_identity"}, false},
		{"wait-uncertain", &processwait.Failure{Code: "process_identity", Uncertain: true}, true},
		{"wait-typed-nil", nilWait, true},
		{"input", &inputapp.Failure{Code: "input"}, false},
		{"input-typed-nil", nilInput, true},
		{"protocol", &protocolapp.Failure{Code: "input"}, false},
		{"protocol-internal", &protocolapp.Failure{Code: "internal", Internal: true}, false},
		{"protocol-typed-nil", nilProtocol, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := updaterUncertain(t, port.UpdaterFail(false, c.err)); got != c.want {
				t.Fatalf("uncertain %v, want %v", got, c.want)
			}
			// A caller's uncertainty is never lowered by a certain cause.
			if !updaterUncertain(t, port.UpdaterFail(true, c.err)) {
				t.Fatal("uncertainty lowered")
			}
			if c.err != nil && !errors.Is(port.UpdaterFail(false, c.err), c.err) {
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
	if updaterUncertain(t, port.UpdaterFail(false, certain...)) {
		t.Fatal("127 certain causes are uncertain")
	}
	if !updaterUncertain(t, port.UpdaterFail(false, append(certain, context.Canceled, context.Canceled)...)) {
		t.Fatal("an oversized walk stayed certain")
	}
	deep := error(context.Canceled)
	for range 200 {
		deep = &executionapp.Failure{Code: "input", Cause: deep}
	}
	if !updaterUncertain(t, port.UpdaterFail(false, deep)) {
		t.Fatal("a deep chain stayed certain")
	}
}

func TestUpdaterJoinIsNilWithoutACause(t *testing.T) {
	if port.UpdaterJoin(true) != nil || port.UpdaterJoin(true, nil, nil) != nil {
		t.Fatal("join without a cause")
	}
	single := &executionapp.Failure{Code: "input"}
	err := port.UpdaterJoin(false, nil, single)
	if updaterUncertain(t, err) || !errors.Is(err, single) {
		t.Fatalf("single cause %#v", err)
	}
	if !updaterUncertain(t, port.UpdaterJoin(true, single)) {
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
	if err := port.UpdaterBound(ctx, now.Add(time.Second), clock); err != nil {
		t.Fatal(err)
	}
	//nolint:staticcheck // A nil context is the refused input.
	if err := port.UpdaterBound(nil, now.Add(time.Second), clock); err == nil || updaterUncertain(t, err) {
		t.Fatalf("nil context %v", err)
	}
	if err := port.UpdaterBound(ctx, time.Time{}, clock); err == nil || updaterUncertain(t, err) {
		t.Fatalf("zero bound %v", err)
	}
	if err := port.UpdaterBound(ctx, now, clock); !errors.Is(err, context.DeadlineExceeded) || updaterUncertain(t, err) {
		t.Fatalf("elapsed bound %v", err)
	}
	// A context deadline that already passed is late even when its timer lags.
	if err := port.UpdaterBound(deadlineContext{ctx, now}, now.Add(time.Second), clock); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("lagging deadline %v", err)
	}
	canceled, cancel := context.WithCancelCause(ctx)
	cause := errors.New("private cause")
	cancel(cause)
	if err := port.UpdaterBound(canceled, now.Add(time.Second), clock); !errors.Is(err, context.Canceled) || !errors.Is(err, cause) || !updaterUncertain(t, err) {
		t.Fatalf("canceled %v", err)
	}
	calls := 0
	_ = port.UpdaterBound(deadlineContext{ctx, now.Add(time.Hour)}, now.Add(time.Second), func() time.Time { calls++; return now })
	if calls != 2 {
		t.Fatalf("the bound and the deadline each read the clock: %d reads", calls)
	}
}

func TestUpdaterLogCodePrefersTheExecutionOwner(t *testing.T) {
	execution := &executionapp.Failure{Phase: "refused", Code: "operation_exists"}
	native := &port.HelperRecoveryFailure{Phase: "refused", Code: "digest"}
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
		{port.UpdaterFail(true, execution), "operation_exists"},
		{port.UpdaterFail(true, errors.New("private"), native), "digest"},
		{errors.Join(native, execution), "operation_exists"},
		{&helperrecovery.Failure{Phase: "refused", Code: "recovery_pair"}, "helper_failed"},
		{&executionapp.Failure{Phase: "refused", Code: "", Cause: native}, ""},
	} {
		if got := port.UpdaterLogCode(tc.err); got != tc.want {
			t.Fatalf("UpdaterLogCode(%v) = %q, want %q", tc.err, got, tc.want)
		}
	}
}
