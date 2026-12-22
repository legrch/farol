package updater

import (
	"bytes"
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
	updaterdomain "github.com/legrch/farol/modules/release/domain/updater"
	"github.com/legrch/farol/modules/release/infra/native/handoff"
	inputnative "github.com/legrch/farol/modules/release/infra/native/helperinput"
	"github.com/legrch/farol/modules/release/infra/native/helperlocks"
	protocolnative "github.com/legrch/farol/modules/release/infra/native/helperprotocol"
	"github.com/legrch/farol/modules/release/infra/native/helperroutes"
	"github.com/legrch/farol/modules/release/infra/native/slotbinding"
)

// The pre-ACK refusal contract (see refusal.go) is asserted for the
// closed and the live compositions through one table. Both use the private
// symbolic seams of their unit fixtures; the native lanes prove the real
// descriptors and owners.

// refusalSite names where a failure is injected into a composition.
type refusalSite string

const (
	siteReady     refusalSite = "ready"
	siteCheck     refusalSite = "check"     // The first custody fence.
	siteAdmission refusalSite = "admission" // Admission construction.
	siteConfirm   refusalSite = "confirm"   // Live only: process identity.
	siteAcquire   refusalSite = "acquire"   // Live only: update lock.
	// siteRoutes is an error WithFiles returns before invoking the callback.
	siteRoutes    refusalSite = "routes"
	siteOpen      refusalSite = "open"      // Route opening.
	siteCapture   refusalSite = "capture"   // Live only: original running marker.
	siteMilestone refusalSite = "milestone" // Live only: Milestone construction.
)

type refusalRun struct {
	line   []byte
	exit   int
	frames [][]byte
	input  []byte
	// Effects that must never follow a refusal.
	effects int
	events  []string
}

type refusalInput struct {
	site refusalSite
	err  error
	// boundary selects the custody fence for siteCheck; zero is the first.
	boundary int
	// Seam behaviours.
	emitErr, channelClose error
	retainBeforeReady     bool
	expireBeforeReady     bool
	routeClose            error // Routes Close result.
	expireAtRoutes        bool
}

type refusalHarness struct {
	name string
	run  func(t *testing.T, in refusalInput) refusalRun
	live bool
}

func closedRefusalRun(t *testing.T, in refusalInput) refusalRun {
	t.Helper()
	f := newClosedHelperFixture(t)
	deps := f.deps()
	f.emitErr, f.channelClose = in.emitErr, in.channelClose
	until := time.Now().Add(10 * time.Second)
	switch in.site {
	case siteReady:
		f.readyErr = in.err
	case siteCheck:
		f.failCheck, f.checkErr = max(in.boundary, 1), in.err
	case siteAdmission:
		deps.admission = func(port.UpdaterFiles, port.UpdaterLease, port.HelperRequest, []byte, time.Time) (port.UpdaterAdmission, error) {
			f.event("admission")
			return nil, in.err
		}
	case siteOpen:
		deps.open = func(context.Context, port.HelperRequest, time.Time) (port.UpdaterRoutes, error) {
			f.event("open")
			return nil, in.err
		}
	case siteRoutes:
		f.routesPreErr, f.routeClose = in.err, in.routeClose
	default:
		t.Fatal("site", in.site)
	}
	if in.expireAtRoutes {
		until = time.Now().Add(60 * time.Millisecond)
		f.beforeRoutes = func() { time.Sleep(90 * time.Millisecond) }
	}
	if in.retainBeforeReady {
		f.beforeReady = func(context.Context) { f.readyHelper.retainUnknown(errors.New("sticky")) }
	}
	if in.expireBeforeReady {
		until = time.Now().Add(60 * time.Millisecond)
		f.beforeReady = func(context.Context) { time.Sleep(90 * time.Millisecond) }
	}
	line, exit := closedEntryLine(context.Background(), until, deps)
	return refusalRun{line, exit, f.frames, f.input, f.execCalls + f.acquired + f.callback, f.events}
}

func liveRefusalRun(t *testing.T, in refusalInput) refusalRun {
	t.Helper()
	f := newLiveHelperFixture(t)
	deps := f.deps()
	f.emitErr, f.channelClose = in.emitErr, in.channelClose
	until := time.Now().Add(10 * time.Second)
	switch in.site {
	case siteReady:
		f.readyErr = in.err
	case siteCheck:
		f.failCheck, f.checkErr = max(in.boundary, 1), in.err
	case siteAdmission:
		deps.admission = func(port.UpdaterFiles, port.HelperRequest, []byte, time.Time) (port.UpdaterLiveAdmission, error) {
			f.event("admission")
			return nil, in.err
		}
	case siteOpen:
		deps.open = func(context.Context, port.HelperRequest, time.Time) (port.UpdaterRoutes, error) {
			f.event("open")
			return nil, in.err
		}
	case siteConfirm:
		f.confirmErr = in.err
	case siteAcquire:
		f.acquireErr = in.err
	case siteCapture:
		f.captureErr = in.err
	case siteMilestone:
		deps.milestone = func(context.Context, port.HelperRequest, ...port.HelperRecoveryPolicies) (port.UpdaterMilestone, error) {
			f.event("milestone")
			return nil, in.err
		}
	case siteRoutes:
		f.routesPreErr, f.routeClose = in.err, in.routeClose
	default:
		t.Fatal("site", in.site)
	}
	if in.expireAtRoutes {
		until = time.Now().Add(60 * time.Millisecond)
		f.beforeRoutes = func() { time.Sleep(90 * time.Millisecond) }
	}
	if in.retainBeforeReady {
		f.beforeReady = func(h helper) { h.retainUnknown(errors.New("sticky")) }
	}
	if in.expireBeforeReady {
		until = time.Now().Add(60 * time.Millisecond)
		f.beforeReady = func(helper) { time.Sleep(90 * time.Millisecond) }
	}
	line, exit := liveEntryLine(context.Background(), until, deps)
	return refusalRun{line, exit, f.frames, f.input, f.execCalls + f.count("wait") + f.count("quit"), f.events}
}

var refusalHarnesses = []refusalHarness{
	{name: "closed", run: closedRefusalRun},
	{name: "live", run: liveRefusalRun, live: true},
}

func refusalLine(phase, code string) string {
	return `{"phase": "` + phase + `", "error": "` + code + `", "operationId": "` + closedHelperEntryTestID + `"}` + "\n"
}

// wantRefusedFrame is the exact frame the existing protocol owner builds.
func wantRefusedFrame(t *testing.T, input []byte, code string) []byte {
	t.Helper()
	protocol, err := protocolapp.Binder{Parser: inputapp.NewRequests(inputnative.JSONDecoder{}), Codec: protocolnative.JSONCodec{}}.Bind(context.Background(), input)
	if err != nil {
		t.Fatal(err)
	}
	want, err := protocol.BuildHandoff(context.Background(), protocolapp.Refused, &code)
	if err != nil || len(want) == 0 {
		t.Fatal("refused frame", err)
	}
	return want
}

func TestHelperCleanPreACKRefusalSendsOneRefusedFrame(t *testing.T) {
	type tc struct {
		name        string
		in          refusalInput
		phase, code string
		liveOnly    bool
	}
	cases := []tc{
		{name: "readiness-operation_exists", in: refusalInput{site: siteReady, err: &executionapp.Failure{Phase: "refused", Code: "operation_exists"}}, phase: "refused", code: "operation_exists"},
		{name: "readiness-staged_missing", in: refusalInput{site: siteReady, err: &executionapp.Failure{Phase: "refused", Code: "staged_missing"}}, phase: "refused", code: "staged_missing"},
		{name: "readiness-digest-keeps-its-phase", in: refusalInput{site: siteReady, err: &executionapp.Failure{Phase: "prepared", Code: "digest"}}, phase: "prepared", code: "digest"},
		{name: "slot-binding-at-admission", in: refusalInput{site: siteAdmission, err: &slotbinding.VerificationFailure{Code: "slot_binding_mismatch"}}, phase: "refused", code: "slot_binding_mismatch"},
		{name: "slot-binding-at-custody-fence", in: refusalInput{site: siteCheck, err: &slotbinding.VerificationFailure{Code: "slot_binding_changed"}}, phase: "refused", code: "slot_binding_changed"},
		{name: "custody-code", in: refusalInput{site: siteCheck, err: handoff.ErrProcessRunning}, phase: "refused", code: "closed_process_running"},
		{name: "route-refusal", in: refusalInput{site: siteAdmission, err: &helperroutes.Error{Code: helperroutes.CodeChanged}}, phase: "refused", code: "changed"},
		{name: "route-verification-before-callback", in: refusalInput{site: siteRoutes, err: &helperroutes.Error{Code: helperroutes.CodeChanged}}, phase: "refused", code: "changed"},
		{name: "live-identity-mismatch", in: refusalInput{site: siteConfirm, err: &processwait.Failure{Code: "process_identity"}}, phase: "refused", code: "process_identity", liveOnly: true},
		{name: "live-update-busy", in: refusalInput{site: siteAcquire, err: &helperlocks.Failure{Code: "update_busy"}}, phase: "refused", code: "update_busy", liveOnly: true},
	}
	for _, h := range refusalHarnesses {
		for _, c := range cases {
			if c.liveOnly && !h.live {
				continue
			}
			t.Run(h.name+"/"+c.name, func(t *testing.T) {
				r := h.run(t, c.in)
				if r.exit != 70 || string(r.line) != refusalLine(c.phase, c.code) {
					t.Fatalf("exit %d line %q", r.exit, r.line)
				}
				if len(r.frames) != 1 || !bytes.Equal(r.frames[0], wantRefusedFrame(t, r.input, c.code)) {
					t.Fatalf("frames %q", r.frames)
				}
				if r.effects != 0 {
					t.Fatalf("a refusal reached an effect: %v", r.events)
				}
				for _, e := range []string{"continue", "execute", "callback"} {
					if closedHelperHas(r.events, e) {
						t.Fatalf("refusal reached %s: %v", e, r.events)
					}
				}
			})
		}
	}
}

func TestHelperPreACKFailuresStayUnknownWithoutAFrame(t *testing.T) {
	clean := func() *executionapp.Failure { return &executionapp.Failure{Phase: "refused", Code: "operation_exists"} }
	var typedNil *executionapp.Failure
	cases := map[string]refusalInput{
		"uncertain":       {site: siteReady, err: &executionapp.Failure{Phase: "refused", Code: "operation_exists", Uncertain: true}},
		"internal":        {site: siteReady, err: &executionapp.Failure{Phase: "refused", Code: "internal", Internal: true}},
		"opaque":          {site: siteReady, err: errors.New("opaque")},
		"joined":          {site: siteReady, err: errors.Join(clean())},
		"wrapped":         {site: siteReady, err: fmt.Errorf("wrapped: %w", clean())},
		"typed-nil":       {site: siteReady, err: typedNil},
		"bad-code":        {site: siteReady, err: &executionapp.Failure{Phase: "refused", Code: "Not A Code"}},
		"bad-phase":       {site: siteReady, err: &executionapp.Failure{Phase: "Not A Phase", Code: "operation_exists"}},
		"slot-internal":   {site: siteAdmission, err: &slotbinding.VerificationFailure{Code: "slot_binding_internal"}},
		"slot-flagged":    {site: siteAdmission, err: &slotbinding.VerificationFailure{Code: "slot_binding_mismatch", Internal: true}},
		"handoff-unsure":  {site: siteCheck, err: &handoff.Failure{Code: handoff.ErrProcessRunning, Uncertain: true}},
		"sticky":          {site: siteReady, err: clean(), retainBeforeReady: true},
		"bound-elapsed":   {site: siteReady, err: clean(), expireBeforeReady: true},
		"opaque-check":    {site: siteCheck, err: errors.New("opaque")},
		"opaque-ctor":     {site: siteAdmission, err: errors.New("opaque")},
		"cancel-in-check": {site: siteCheck, err: context.Canceled},
		// WithFiles failed before invoking the callback.
		"routes-close-fails": {site: siteRoutes, err: &helperroutes.Error{Code: helperroutes.CodeChanged}, routeClose: errors.New("close failed")},
		"routes-bound":       {site: siteRoutes, err: &helperroutes.Error{Code: helperroutes.CodeChanged}, expireAtRoutes: true},
		"routes-internal":    {site: siteRoutes, err: &helperroutes.Error{Code: helperroutes.CodeChanged, Internal: true}},
		"routes-uncertain":   {site: siteRoutes, err: &handoff.Failure{Code: handoff.ErrPathReplaced, Uncertain: true}},
		"routes-joined":      {site: siteRoutes, err: errors.Join(&helperroutes.Error{Code: helperroutes.CodeChanged})},
		"routes-opaque":      {site: siteRoutes, err: errors.New("opaque")},
	}
	for _, h := range refusalHarnesses {
		for name, in := range cases {
			t.Run(h.name+"/"+name, func(t *testing.T) {
				r := h.run(t, in)
				// The ID is learned when the readiness scope holds the parsed request;
				// an earlier failure names none.
				want := liveHelperUnknownLine
				if !closedHelperHas(r.events, "ready") {
					want = `{"phase": "unknown", "error": "internal"}` + "\n"
				}
				if r.exit != 79 || string(r.line) != want {
					t.Fatalf("exit %d line %q want %q", r.exit, r.line, want)
				}
				if len(r.frames) != 0 || r.effects != 0 {
					t.Fatalf("an unproven failure sent a frame or reached an effect: %q %v", r.frames, r.events)
				}
			})
		}
	}
}

// A failed refused-frame write may have exposed bytes: unknown, one attempt only.
func TestHelperRefusedFrameWriteFailureIsUnknownAndNeverRetried(t *testing.T) {
	for _, h := range refusalHarnesses {
		t.Run(h.name, func(t *testing.T) {
			r := h.run(t, refusalInput{site: siteReady, err: &executionapp.Failure{Phase: "refused", Code: "digest"}, emitErr: errors.New("write failed")})
			if r.exit != 79 || string(r.line) != liveHelperUnknownLine {
				t.Fatalf("exit %d line %q", r.exit, r.line)
			}
			if len(r.frames) != 1 {
				t.Fatalf("refused frame attempts %d, want exactly one", len(r.frames))
			}
			if r.effects != 0 {
				t.Fatal("effects after a failed refusal", r.events)
			}
		})
	}
}

// Cleanup that fails after the refused frame makes the outcome unknown.
func TestHelperRefusedFrameThenCleanupFailureIsUnknown(t *testing.T) {
	for _, h := range refusalHarnesses {
		t.Run(h.name, func(t *testing.T) {
			r := h.run(t, refusalInput{site: siteReady, err: &executionapp.Failure{Phase: "refused", Code: "digest"}, channelClose: errors.New("close failed")})
			if r.exit != 79 || string(r.line) != liveHelperUnknownLine || len(r.frames) != 1 {
				t.Fatalf("exit %d line %q frames %d", r.exit, r.line, len(r.frames))
			}
		})
	}
}

// After the first frame no refused frame follows: the post-ACK failure is unknown
// and the only frame is the ready / waiting_for_exit one.
func TestHelperNoRefusedFrameAfterTheFirstFrame(t *testing.T) {
	t.Run("closed", func(t *testing.T) {
		f := newClosedHelperFixture(t)
		f.continueErr = handoff.ErrProcessRunning
		line, exit := closedHelperEntryRun(t, f)
		if exit != 79 || string(line) != liveHelperUnknownLine || len(f.frames) != 1 || bytes.Contains(f.frames[0], []byte(`"refused"`)) {
			t.Fatalf("exit %d line %q frames %q", exit, line, f.frames)
		}
		g := newClosedHelperFixture(t)
		g.failCheck, g.checkErr = 3, handoff.ErrProcessRunning // The fence after the ready frame.
		line, exit = closedHelperEntryRun(t, g)
		if exit != 79 || string(line) != liveHelperUnknownLine || len(g.frames) != 1 || bytes.Contains(g.frames[0], []byte(`"refused"`)) {
			t.Fatalf("exit %d line %q frames %q", exit, line, g.frames)
		}
	})
	t.Run("live", func(t *testing.T) {
		for name, set := range map[string]func(*liveHelperFixture){
			"wait":  func(f *liveHelperFixture) { f.waitErr = &processwait.Failure{Code: "process_running"} },
			"quit":  func(f *liveHelperFixture) { f.quitErr = handoff.ErrQuitStale },
			"fence": func(f *liveHelperFixture) { f.failCheck, f.checkErr = 5, handoff.ErrProcessRunning },
		} {
			t.Run(name, func(t *testing.T) {
				f := newLiveHelperFixture(t)
				set(f)
				line, exit := f.entry()
				if exit != 79 || string(line) != liveHelperUnknownLine || len(f.frames) != 1 || bytes.Contains(f.frames[0], []byte(`"refused"`)) {
					t.Fatalf("exit %d line %q frames %q", exit, line, f.frames)
				}
			})
		}
	})
}

// refusalOf is the one classification of a direct pre-ACK error.
// Each owner's own flags and canonical text decide; nothing unwraps, and a
// phase or code outside the parser patterns is never a refusal.
func TestHelperRefusalOfClassifiesEachOwnerDirectly(t *testing.T) {
	var (
		nilRecord    *refusalRecord
		nilExecution *executionapp.Failure
		nilRecovery  *helperrecovery.Failure
		nilHandoff   *handoff.Failure
		nilSlot      *slotbinding.VerificationFailure
		nilRoutes    *helperroutes.Error
		nilLocks     *helperlocks.Failure
		nilInput     *inputapp.Failure
		nilProtocol  *protocolapp.Failure
		nilWait      *processwait.Failure
	)
	clean := &executionapp.Failure{Phase: "refused", Code: "operation_exists"}
	for _, tc := range []struct {
		name        string
		err         error
		phase, code string
	}{
		{name: "record", err: &refusalRecord{phase: "prepared", code: "digest"}, phase: "prepared", code: "digest"},
		{name: "record-bad-phase", err: &refusalRecord{phase: "Prepared", code: "digest"}},
		{name: "record-typed-nil", err: nilRecord},
		{name: "execution", err: &executionapp.Failure{Phase: "verified", Code: "target_verification"}, phase: "verified", code: "target_verification"},
		{name: "execution-with-cause", err: &executionapp.Failure{Phase: "refused", Code: "journal_invalid", Cause: context.Canceled}, phase: "refused", code: "journal_invalid"},
		{name: "execution-internal", err: &executionapp.Failure{Phase: "refused", Code: "internal", Internal: true}},
		{name: "execution-uncertain", err: &executionapp.Failure{Phase: "refused", Code: "operation_exists", Uncertain: true}},
		{name: "execution-typed-nil", err: nilExecution},
		{name: "execution-long-code", err: &executionapp.Failure{Phase: "refused", Code: "a" + string(bytes.Repeat([]byte("b"), 80))}},
		{name: "execution-long-phase", err: &executionapp.Failure{Phase: string(bytes.Repeat([]byte("a"), 41)), Code: "x"}},
		{name: "execution-empty-code", err: &executionapp.Failure{Phase: "refused"}},
		{name: "recovery", err: &helperrecovery.Failure{Phase: "prepared", Code: "recovery_pair"}, phase: "prepared", code: "recovery_pair"},
		{name: "recovery-internal", err: &helperrecovery.Failure{Phase: "prepared", Code: "recovery_pair", Internal: true}},
		{name: "recovery-uncertain", err: &helperrecovery.Failure{Phase: "prepared", Code: "recovery_pair", Uncertain: true}},
		{name: "recovery-typed-nil", err: nilRecovery},
		{name: "handoff-failure", err: &handoff.Failure{Code: handoff.ErrProcessRunning}, phase: "refused", code: "closed_process_running"},
		{name: "handoff-failure-internal", err: &handoff.Failure{Code: handoff.ErrProcessRunning, Internal: true}},
		{name: "handoff-failure-uncertain", err: &handoff.Failure{Code: handoff.ErrProcessRunning, Uncertain: true}},
		{name: "handoff-failure-typed-nil", err: nilHandoff},
		{name: "handoff-code", err: handoff.ErrQuitStale, phase: "refused", code: string(handoff.ErrQuitStale)},
		{name: "handoff-code-canceled", err: handoff.ErrCanceled, phase: "refused", code: "context_cancelled"},
		{name: "slot", err: &slotbinding.VerificationFailure{Code: "slot_binding_changed"}, phase: "refused", code: "slot_binding_changed"},
		{name: "slot-internal-code", err: &slotbinding.VerificationFailure{Code: "slot_binding_internal"}},
		{name: "slot-internal-flag", err: &slotbinding.VerificationFailure{Code: "slot_binding_mismatch", Internal: true}},
		{name: "slot-unlisted-code", err: &slotbinding.VerificationFailure{Code: "slot_binding_other"}},
		{name: "slot-typed-nil", err: nilSlot},
		{name: "routes", err: &helperroutes.Error{Code: helperroutes.CodeMissing}, phase: "refused", code: "missing"},
		{name: "routes-native-code", err: &helperroutes.Error{Code: helperroutes.CodeNative}, phase: "refused", code: "native"},
		{name: "routes-unlisted-code", err: &helperroutes.Error{Code: "other"}},
		{name: "routes-internal", err: &helperroutes.Error{Code: helperroutes.CodeChanged, Internal: true}},
		{name: "routes-typed-nil", err: nilRoutes},
		{name: "locks", err: &helperlocks.Failure{Code: "owner_lease_held"}, phase: "refused", code: "owner_lease_held"},
		{name: "locks-io", err: &helperlocks.Failure{Code: "lock_io"}},
		{name: "locks-unlisted-code", err: &helperlocks.Failure{Code: "lock_other"}},
		{name: "locks-internal", err: &helperlocks.Failure{Code: "update_busy", Internal: true}},
		{name: "locks-uncertain", err: &helperlocks.Failure{Code: "update_busy", Uncertain: true}},
		{name: "locks-typed-nil", err: nilLocks},
		{name: "input", err: &inputapp.Failure{Code: "input_schema"}, phase: "refused", code: "input_schema"},
		{name: "input-bad-code", err: &inputapp.Failure{Code: "Input"}},
		{name: "input-typed-nil", err: nilInput},
		{name: "protocol", err: &protocolapp.Failure{Code: "slot_binding_invalid"}, phase: "refused", code: "slot_binding_invalid"},
		{name: "protocol-internal", err: &protocolapp.Failure{Code: "internal", Internal: true}},
		{name: "protocol-typed-nil", err: nilProtocol},
		{name: "wait", err: &processwait.Failure{Code: "process_identity"}, phase: "refused", code: "process_identity"},
		{name: "wait-uncertain", err: &processwait.Failure{Code: "process_unknown", Uncertain: true}},
		{name: "wait-typed-nil", err: nilWait},
		{name: "process-probe", err: &port.ProcessProbeFailure{Kind: port.ProcessProbeInput}},
		{name: "recovery-port", err: &port.HelperRecoveryFailure{Phase: "refused", Code: "digest"}},
		{name: "nil", err: nil},
		{name: "opaque", err: errors.New("operation_exists")},
		{name: "joined", err: errors.Join(clean)},
		{name: "wrapped", err: fmt.Errorf("wrapped: %w", clean)},
		{name: "scope-failure", err: fail(false, clean)},
		{name: "sent-refusal", err: &refused{operationID: closedHelperEntryTestID, phase: "refused", code: "digest"}},
		{name: "canceled", err: context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			phase, code, ok := refusalOf(tc.err)
			if ok != (tc.code != "") || phase != tc.phase || code != tc.code {
				t.Fatalf("got %q %q %t, want %q %q", phase, code, ok, tc.phase, tc.code)
			}
		})
	}
}

// Every pre-ACK site that can see a provably clean refusal sends exactly the one
// refused frame the protocol owner builds and reports the refusal's own phase,
// code and operation ID with exit 70; nothing after it runs. The boundary of a
// custody fence is its position in the composition's order.
func TestHelperCleanRefusalAtEveryPreACKSite(t *testing.T) {
	type tc struct {
		name        string
		in          refusalInput
		phase, code string
		// readied: the site follows readiness (a later boundary).
		readied bool
	}
	closed := []tc{
		{name: "open", in: refusalInput{site: siteOpen, err: &helperroutes.Error{Code: helperroutes.CodeMissing}}, phase: "refused", code: "missing"},
		{name: "routes-before-callback", in: refusalInput{site: siteRoutes, err: &helperroutes.Error{Code: helperroutes.CodeType}}, phase: "refused", code: "type"},
		{name: "admission", in: refusalInput{site: siteAdmission, err: handoff.ErrLeaseIdentity}, phase: "refused", code: string(handoff.ErrLeaseIdentity)},
		{name: "first-fence", in: refusalInput{site: siteCheck, boundary: 1, err: &helperlocks.Failure{Code: "lock_replaced"}}, phase: "refused", code: "lock_replaced"},
		{name: "readiness-recovery-owner", in: refusalInput{site: siteReady, err: &helperrecovery.Failure{Phase: "prepared", Code: "recovery_pair"}}, phase: "prepared", code: "recovery_pair", readied: true},
		{name: "readiness-record", in: refusalInput{site: siteReady, err: &refusalRecord{phase: "refused", code: "closed_rollback_pair"}}, phase: "refused", code: "closed_rollback_pair", readied: true},
		{name: "fence-after-readiness", in: refusalInput{site: siteCheck, boundary: 2, err: &slotbinding.VerificationFailure{Code: "slot_binding_missing"}}, phase: "refused", code: "slot_binding_missing", readied: true},
	}
	live := []tc{
		{name: "milestone", in: refusalInput{site: siteMilestone, err: &executionapp.Failure{Phase: "refused", Code: "input"}}, phase: "refused", code: "input"},
		{name: "open", in: refusalInput{site: siteOpen, err: &helperroutes.Error{Code: helperroutes.CodeMissing}}, phase: "refused", code: "missing"},
		{name: "routes-before-callback", in: refusalInput{site: siteRoutes, err: &helperroutes.Error{Code: helperroutes.CodeType}}, phase: "refused", code: "type"},
		{name: "admission", in: refusalInput{site: siteAdmission, err: &slotbinding.VerificationFailure{Code: "slot_binding_type"}}, phase: "refused", code: "slot_binding_type"},
		{name: "first-fence", in: refusalInput{site: siteCheck, boundary: 1, err: &helperlocks.Failure{Code: "lock_replaced"}}, phase: "refused", code: "lock_replaced"},
		{name: "update-lock", in: refusalInput{site: siteAcquire, err: &helperlocks.Failure{Code: "lock_parent_changed"}}, phase: "refused", code: "lock_parent_changed"},
		{name: "fence-after-update-lock", in: refusalInput{site: siteCheck, boundary: 2, err: handoff.ErrStateChanged}, phase: "refused", code: string(handoff.ErrStateChanged)},
		{name: "marker", in: refusalInput{site: siteCapture, err: &handoff.Failure{Code: handoff.ErrPathReplaced}}, phase: "refused", code: string(handoff.ErrPathReplaced)},
		{name: "fence-after-marker", in: refusalInput{site: siteCheck, boundary: 3, err: &slotbinding.VerificationFailure{Code: "slot_binding_changed"}}, phase: "refused", code: "slot_binding_changed"},
		{name: "readiness-recovery-owner", in: refusalInput{site: siteReady, err: &helperrecovery.Failure{Phase: "prepared", Code: "recovery_pair"}}, phase: "prepared", code: "recovery_pair", readied: true},
		{name: "readiness-record", in: refusalInput{site: siteReady, err: &refusalRecord{phase: "refused", code: "rollback_pair"}}, phase: "refused", code: "rollback_pair", readied: true},
		{name: "identity", in: refusalInput{site: siteConfirm, err: &processwait.Failure{Code: "process_reused"}}, phase: "refused", code: "process_reused", readied: true},
		{name: "fence-before-frame", in: refusalInput{site: siteCheck, boundary: 4, err: handoff.ErrProcessRunning}, phase: "refused", code: "closed_process_running", readied: true},
	}
	for _, h := range refusalHarnesses {
		cases := closed
		if h.live {
			cases = live
		}
		for _, c := range cases {
			t.Run(h.name+"/"+c.name, func(t *testing.T) {
				r := h.run(t, c.in)
				if r.exit != 70 || string(r.line) != refusalLine(c.phase, c.code) {
					t.Fatalf("exit %d line %q events %v", r.exit, r.line, r.events)
				}
				if len(r.frames) != 1 || !bytes.Equal(r.frames[0], wantRefusedFrame(t, r.input, c.code)) {
					t.Fatalf("frames %q", r.frames)
				}
				if r.effects != 0 {
					t.Fatalf("a refusal reached an effect: %v", r.events)
				}
				if closedHelperHas(r.events, "ready") != c.readied {
					t.Fatalf("site precedes or follows readiness unexpectedly: %v", r.events)
				}
				for _, e := range []string{"continue", "execute", "callback", "wait", "quit"} {
					if closedHelperHas(r.events, e) {
						t.Fatalf("refusal reached %s: %v", e, r.events)
					}
				}
			})
		}
	}
}

// The handoff phases the updaters send are the protocol owner's own wire
// constants.
func TestFramePhasesAreTheProtocolOwners(t *testing.T) {
	if updaterdomain.ClosedPredecessorReady != protocolapp.ClosedPredecessorReady || updaterdomain.WaitingForExit != protocolapp.WaitingForExit || updaterdomain.RefusedPhase != protocolapp.Refused {
		t.Fatal("a frame phase diverged from the protocol owner")
	}
}
