package recovery

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	inputapp "github.com/legrch/farol/apps/engine/modules/release/app/services/input"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"os"
	"reflect"
	"strings"
	"sync"
	"syscall"
	"testing"
)

type parserFunc func(context.Context, []byte) (release.HelperRequest, error)

func (f parserFunc) Parse(ctx context.Context, b []byte) (release.HelperRequest, error) {
	return f(ctx, b)
}

func requestFixture() release.HelperRequest {
	location := "shared"
	return release.HelperRequest{Schema: "farol.installed-update/1", Action: "recover", Home: "/fixture/home", OperationID: strings.Repeat("a", 32),
		Source: release.HelperBuild{Digest: strings.Repeat("b", 64), Version: "0.3.0", BuildID: strings.Repeat("c", 64)},
		Target: release.HelperBuild{Digest: strings.Repeat("d", 64), Version: "0.4.0", BuildID: strings.Repeat("e", 64)},
		Drain:  release.HelperDrain{Status: "reconciled", AcceptedSource: strings.Repeat("c", 64), AcceptedTarget: strings.Repeat("e", 64)},
		PID:    2345, ProcessStart: "Thu Oct 15 12:34:56 2026", WaitSeconds: 30, Relaunch: true, InstallLocation: &location,
	}
}

var entryNames = [...]string{"app", "staged", "previous", "failed", "rejected"}

type fixtureEntry struct {
	meta  client.HelperRecoveryEntrySnapshot
	build release.HelperBuild
}

type runtimeFixture struct {
	t       *testing.T
	request release.HelperRequest
	phase   string
	entries [5]fixtureEntry
	trace   []string
	hook    func(string) error
	ctx     context.Context
}

func newRuntime(t *testing.T, r release.HelperRequest, phase, pattern string) *runtimeFixture {
	f := &runtimeFixture{t: t, request: r, phase: phase}
	for i, kind := range pattern {
		if kind == '-' {
			continue
		}
		f.entries[i].meta = client.HelperRecoveryEntrySnapshot{Present: true, Directory: true, OwnedByEffectiveUser: true, Identity: release.HelperIdentity{Device: "1", Inode: fmt.Sprint(i + 1)}}
		switch kind {
		case 's':
			f.entries[i].build = r.Source
		case 't':
			f.entries[i].build = r.Target
		case 'x':
			f.entries[i].build = release.HelperBuild{Digest: "other", Version: "other", BuildID: "other"}
		default:
			t.Fatal("invalid fixture pattern")
		}
	}
	return f
}

func (f *runtimeFixture) call(ctx context.Context, name string) error {
	if f.ctx != nil && f.ctx != ctx {
		f.t.Fatal("substituted original context/deadline")
	}
	f.trace = append(f.trace, name)
	if f.hook != nil {
		return f.hook(name)
	}
	return nil
}
func (f *runtimeFixture) ReadPhase(ctx context.Context) (string, error) {
	err := f.call(ctx, "phase")
	return f.phase, err
}
func (f *runtimeFixture) Entries(ctx context.Context) (client.HelperRecoveryEntries, error) {
	err := f.call(ctx, "entries")
	return client.HelperRecoveryEntries{App: f.entries[0].meta, Staged: f.entries[1].meta, Previous: f.entries[2].meta, Failed: f.entries[3].meta, RejectedTarget: f.entries[4].meta}, err
}
func (f *runtimeFixture) buildName(b release.HelperBuild) string {
	if b == f.request.Source {
		return "s"
	}
	if b == f.request.Target {
		return "t"
	}
	f.t.Fatal("unexpected build")
	return ""
}
func (f *runtimeFixture) MatchesTree(ctx context.Context, e client.HelperRecoveryEntry, b release.HelperBuild) (bool, error) {
	err := f.call(ctx, "matches:"+entryNames[e]+":"+f.buildName(b))
	return f.entries[e].meta.Present && f.entries[e].build == b, err
}
func (f *runtimeFixture) VerifyTree(ctx context.Context, e client.HelperRecoveryEntry, b release.HelperBuild) error {
	if err := f.call(ctx, "verify:"+entryNames[e]+":"+f.buildName(b)); err != nil {
		return err
	}
	if !f.entries[e].meta.Present || f.entries[e].build != b {
		return nativeRefusal("fixture_tree")
	}
	return nil
}
func (f *runtimeFixture) Fence(ctx context.Context) error { return f.call(ctx, "fence") }
func (f *runtimeFixture) Rename(ctx context.Context, a, b client.HelperRecoveryEntry, id release.HelperIdentity) error {
	if err := f.call(ctx, "rename:"+entryNames[a]+":"+entryNames[b]); err != nil {
		return err
	}
	if !f.entries[a].meta.Present || !f.entries[a].meta.Directory || f.entries[a].meta.Identity != id {
		return nativeRefusal("source_replaced")
	}
	if f.entries[b].meta.Present {
		return nativeRefusal("destination_exists")
	}
	f.entries[b], f.entries[a] = f.entries[a], fixtureEntry{}
	return nil
}
func (f *runtimeFixture) Exchange(ctx context.Context, a, b client.HelperRecoveryEntry, aid, bid release.HelperIdentity) error {
	if err := f.call(ctx, "exchange:"+entryNames[a]+":"+entryNames[b]); err != nil {
		return err
	}
	if !f.entries[a].meta.Present || !f.entries[b].meta.Present || f.entries[a].meta.Identity != aid || f.entries[b].meta.Identity != bid {
		return nativeRefusal("exchange_precondition")
	}
	f.entries[a], f.entries[b] = f.entries[b], f.entries[a]
	return nil
}
func (f *runtimeFixture) WritePhase(ctx context.Context, phase string) error {
	if err := f.call(ctx, "write:"+phase); err != nil {
		return err
	}
	f.phase = phase
	return nil
}
func nativeRefusal(code string) error {
	return &release.HelperRecoveryFailure{Code: code, Phase: "refused"}
}

func bind(t *testing.T, r release.HelperRequest, runtime client.HelperRecoveryRuntime) *Service {
	t.Helper()
	s, err := Bind(context.Background(), []byte("captured"), parserFunc(func(context.Context, []byte) (release.HelperRequest, error) { return r, nil }), runtime)
	if err != nil {
		t.Fatal(err)
	}
	return s
}
func outcome(phase string, err error) string {
	if err == nil {
		if phase == "" {
			return "ok"
		}
		return phase
	}
	var f *Failure
	if !errors.As(err, &f) {
		return "unexpected unclassified error"
	}
	return f.Code + "@" + f.Phase
}
func requireFailure(t *testing.T, err error, code, phase string, internal, uncertain bool) *Failure {
	t.Helper()
	var f *Failure
	if !errors.As(err, &f) || f.Code != code || f.Phase != phase || f.Internal != internal || f.Uncertain != uncertain || err.Error() != "helper_recovery_failure" {
		t.Fatalf("failure=%#v (%v), want %s/%s internal=%t uncertain=%t", f, err, code, phase, internal, uncertain)
	}
	return f
}

//go:embed testdata/python-oracle.json
var originalOracle []byte

// The fixture is static output of original Python AST functions with only tree
// checks/effects instrumented. It is not a second implementation or native test.
func TestOriginalPythonBranchPhasePairMatrix(t *testing.T) {
	var fixture struct {
		SHA256   string `json:"sha256"`
		Outcomes []string
		Groups   []struct {
			Phase, Action, Inspect, Reconcile string
			Incompatible, Rejected            bool
			Patterns                          []string
		}
	}
	if err := json.Unmarshal(originalOracle, &fixture); err != nil {
		t.Fatal(err)
	}
	source, err := os.ReadFile("../../../../../../../resources/native/update_helper.py")
	if err != nil {
		t.Fatal(err)
	}
	// The static oracle was generated before the 0.5.7/0.5.8 boundary.
	// Require and remove exactly that narrow addition to check the original
	// helper bytes; a separate recovery test covers the new boundary.
	for _, line := range []string{
		"    # 0.5.7 cannot read 0.5.8 send-requested or extended history records.\n",
		"            or (source == \"0.5.7\" and target == \"0.5.8\")\n",
	} {
		if strings.Count(string(source), line) != 1 {
			t.Fatal("expected reviewed predecessor boundary missing or duplicated")
		}
		source = []byte(strings.Replace(string(source), line, "", 1))
	}
	digest := sha256.Sum256(source)
	if hex.EncodeToString(digest[:]) != fixture.SHA256 {
		t.Fatal("original helper changed; regenerate and review static oracle")
	}
	patterns := []string{}
	for i := range 256 {
		patterns = append(patterns, string([]byte{"-stx"[(i/64)%4], "-stx"[(i/16)%4], "-stx"[(i/4)%4], "-stx"[i%4]}))
	}
	rows := 0
	for _, group := range fixture.Groups {
		pairs := group.Patterns
		if len(pairs) == 0 {
			pairs = patterns
		}
		inspections, err := hex.DecodeString(group.Inspect)
		if err != nil || len(inspections) != len(pairs) {
			t.Fatal("invalid inspect oracle")
		}
		reconciliations, err := hex.DecodeString(group.Reconcile)
		if err != nil || len(reconciliations) != len(pairs) {
			t.Fatal("invalid reconcile oracle")
		}
		for i, pattern := range pairs {
			rows++
			r := requestFixture()
			r.Action = group.Action
			if group.Incompatible {
				r.Source.Version = "0.2.0-owner.beta.3"
			}
			for _, method := range []string{"inspect", "reconcile"} {
				f := newRuntime(t, r, group.Phase, pattern)
				if group.Rejected {
					f.entries[4].meta.Present = true
				}
				s := bind(t, r, f)
				want, result := fixture.Outcomes[inspections[i]], ""
				if method == "inspect" {
					result = outcome("", inspect(s, context.Background()))
					for _, call := range f.trace {
						if isEffect(call) || call == "fence" {
							t.Fatal("Inspect effected or fenced", call)
						}
					}
				} else {
					want = fixture.Outcomes[reconciliations[i]]
					p, err := reconcile(s, context.Background())
					result = outcome(p, err)
				}
				if result != want {
					t.Fatalf("row=%d %s phase=%s pair=%s incompatible=%t action=%s rejected=%t got=%s want=%s trace=%v", rows, method, group.Phase, pattern, group.Incompatible, group.Action, group.Rejected, result, want, f.trace)
				}
			}
		}
	}
	if rows != 4354 {
		t.Fatal("oracle row count changed", rows)
	}
}

func isEffect(v string) bool {
	return strings.HasPrefix(v, "rename:") || strings.HasPrefix(v, "exchange:") || strings.HasPrefix(v, "write:")
}

type traceCase struct {
	name, phase, pair, result string
	incompatible              bool
	trace                     []string
}

var traceCases = []traceCase{
	{"cancel unexchanged preparation", "prepared", "st--", "cancelled", false, []string{"phase", "entries", "matches:app:s", "matches:staged:t", "fence", "write:cancelled"}},
	{"finish exchanged preparation", "prepared", "ts--", "verified", false, []string{"phase", "entries", "matches:app:s", "verify:app:t", "verify:staged:s", "fence", "rename:staged:previous", "write:verified"}},
	{"settle installed pair", "new_installed", "t-s-", "verified", false, []string{"phase", "entries", "verify:previous:s", "verify:app:t", "fence", "write:verified"}},
	{"finish preexchange rollback", "rollback_started", "t-s-", "rolled_back", false, []string{"phase", "entries", "matches:app:t", "matches:previous:s", "fence", "exchange:app:previous", "verify:app:s", "verify:previous:t", "fence", "entries", "rename:previous:failed", "write:rolled_back"}},
	{"finish exchanged rollback", "rollback_started", "s-t-", "rolled_back", false, []string{"phase", "entries", "matches:app:t", "verify:app:s", "verify:previous:t", "fence", "entries", "rename:previous:failed", "write:rolled_back"}},
	{"repair former rollback gap", "rollback_started", "--sx", "rolled_back", false, []string{"phase", "entries", "verify:previous:s", "fence", "rename:previous:app", "write:rolled_back"}},
	{"repair former apply gap", "predecessor_saved", "-ts-", "rolled_back", false, []string{"phase", "entries", "verify:previous:s", "verify:staged:t", "fence", "rename:previous:app", "write:rolled_back"}},
	{"record finished rollback", "rollback_started", "s--x", "rolled_back", false, []string{"phase", "entries", "verify:app:s", "fence", "write:rolled_back"}},
	{"retain verified incompatible target", "rollback_started", "t-s-", "verified", true, []string{"phase", "entries", "entries", "matches:app:t", "matches:previous:s", "fence", "entries", "matches:app:t", "matches:previous:s", "write:verified"}},
}

func fixtureCase(t *testing.T, c traceCase) (*Service, *runtimeFixture) {
	r := requestFixture()
	if c.incompatible {
		r.Source.Version = "0.2.0-owner.beta.3"
	}
	f := newRuntime(t, r, c.phase, c.pair)
	return bind(t, r, f), f
}

func TestExactEffectAndJournalOrder(t *testing.T) {
	for _, c := range traceCases {
		t.Run(c.name, func(t *testing.T) {
			s, f := fixtureCase(t, c)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			f.ctx = ctx
			p, err := reconcile(s, ctx)
			if err != nil || p != c.result || !reflect.DeepEqual(f.trace, c.trace) {
				t.Fatal(p, err, f.trace, "want", c.trace)
			}
		})
	}
}

func TestDiagnosticHistoryBoundaryRetainsVerifiedTarget(t *testing.T) {
	r := requestFixture()
	r.Source.Version = "0.5.7"
	r.Target.Version = "0.5.8"
	f := newRuntime(t, r, "rollback_started", "t-s-")
	s := bind(t, r, f)
	phase, err := reconcile(s, context.Background())
	want := []string{"phase", "entries", "entries", "matches:app:t", "matches:previous:s", "fence", "entries", "matches:app:t", "matches:previous:s", "write:verified"}
	if err != nil || phase != "verified" || !reflect.DeepEqual(f.trace, want) {
		t.Fatal(phase, err, f.trace, "want", want)
	}
}

func TestDiagnosticHistoryBoundaryRefusesUnsafeRecoveryPairs(t *testing.T) {
	for _, pattern := range []string{"s-t-", "--sx", "t-sx"} {
		t.Run(pattern, func(t *testing.T) {
			r := requestFixture()
			r.Source.Version = "0.5.7"
			r.Target.Version = "0.5.8"
			f := newRuntime(t, r, "rollback_started", pattern)
			s := bind(t, r, f)
			_, err := reconcile(s, context.Background())
			requireFailure(t, err, "predecessor_state_unqualified", "refused", false, false)
			for _, call := range f.trace {
				if isEffect(call) {
					t.Fatal("unsafe recovery changed state", f.trace)
				}
			}
		})
	}
}

func TestInspectExactPortOrderAndFailures(t *testing.T) {
	cases := []traceCase{
		{"prepared source", "prepared", "st--", "ok", false, []string{"phase", "entries", "matches:app:s", "matches:staged:t"}},
		{"prepared exchanged", "prepared", "ts--", "ok", false, []string{"phase", "entries", "matches:app:s", "matches:app:t", "matches:staged:s"}},
		{"rollback target", "rollback_started", "t-s-", "ok", false, []string{"phase", "entries", "matches:app:t", "matches:previous:s"}},
		{"rollback source", "rollback_started", "s-t-", "ok", false, []string{"phase", "entries", "matches:app:t", "matches:app:s", "matches:previous:t"}},
		{"rolled back other failed bytes", "rolled_back", "s--x", "ok", false, []string{"phase", "entries", "matches:app:s"}},
		{"forward", "rollback_started", "t-s-", "ok", true, []string{"phase", "entries", "matches:app:t", "matches:previous:s"}},
	}
	for _, c := range cases {
		s, f := fixtureCase(t, c)
		if err := inspect(s, context.Background()); err != nil || !reflect.DeepEqual(f.trace, c.trace) {
			t.Fatal(c.name, err, f.trace)
		}
		for stop := range c.trace {
			for _, cancelOnly := range []bool{false, true} {
				s, f := fixtureCase(t, c)
				ctx, cancel := context.WithCancel(context.Background())
				cause := error(syscall.EIO)
				f.hook = func(string) error {
					if len(f.trace)-1 == stop {
						cancel()
						if !cancelOnly {
							return cause
						}
					}
					return nil
				}
				err := inspect(s, ctx)
				code := "internal"
				if cancelOnly {
					code = "canceled"
				}
				requireFailure(t, err, code, "refused", !cancelOnly, false)
				if !reflect.DeepEqual(f.trace, c.trace[:stop+1]) || !errors.Is(err, context.Canceled) {
					t.Fatal("Inspect continued or lost cause", err, f.trace)
				}
				if !cancelOnly && !errors.Is(err, syscall.EIO) {
					t.Fatal("Inspect lost internal failure")
				}
				cancel()
			}
		}
	}
}

// Final success must still check context after a port's post-call check passed.
type finalBoundaryContext struct {
	context.Context
	remaining int
}

type dependencyContext struct {
	context.Context
	err error
}

func (c *dependencyContext) Err() error { return c.err }

func TestWrappedUnknownAndConcurrentDeadlineKeepBothCauses(t *testing.T) {
	s, f := fixtureCase(t, traceCases[0])
	ctx := &dependencyContext{Context: context.Background()}
	native := &release.HelperRecoveryFailure{Code: "move_uncertain", Phase: "refused", Uncertain: true, Cause: syscall.EIO}
	wrapped := fmt.Errorf("private dependency wrapper: %w", native)
	f.hook = func(string) error { ctx.err = context.DeadlineExceeded; return wrapped }
	_, err := reconcile(s, ctx)
	requireFailure(t, err, "internal", "refused", true, true)
	for _, cause := range []error{wrapped, native, syscall.EIO, context.DeadlineExceeded} {
		if !errors.Is(err, cause) {
			t.Fatal("concurrent deadline/dependency cause lost", cause)
		}
	}
}

func TestBindingRetainsDependencyAndConcurrentCancellation(t *testing.T) {
	for _, code := range []string{"input", "acceptance", "opaque"} {
		ctx, cancel := context.WithCancel(context.Background())
		cause := error(&inputapp.Failure{Code: code})
		_, err := Bind(ctx, []byte("captured"), parserFunc(func(context.Context, []byte) (release.HelperRequest, error) {
			cancel()
			return release.HelperRequest{}, cause
		}), &runtimeFixture{})
		want := code
		if code == "opaque" {
			want = "internal"
		}
		requireFailure(t, err, want, "refused", code == "opaque", false)
		if !errors.Is(err, cause) || !errors.Is(err, context.Canceled) {
			t.Fatal("binding lost concurrent cause")
		}
		cancel()
	}
	ctx := &finalBoundaryContext{Context: context.Background()}
	s, err := Bind(ctx, []byte("captured"), parserFunc(func(context.Context, []byte) (release.HelperRequest, error) {
		ctx.remaining = 2
		return requestFixture(), nil
	}), &runtimeFixture{})
	if s != nil {
		t.Fatal("binding published after final cancellation")
	}
	requireFailure(t, err, "canceled", "refused", false, false)
}

func (c *finalBoundaryContext) Err() error {
	if c.remaining > 0 {
		c.remaining--
		if c.remaining == 0 {
			return context.Canceled
		}
	}
	return nil
}

func TestFinalSuccessGuardAndOpaqueClassifiedJoins(t *testing.T) {
	for _, method := range []string{"inspect", "reconcile"} {
		s, f := fixtureCase(t, traceCases[0])
		ctx := &finalBoundaryContext{Context: context.Background()}
		last := "write:cancelled"
		if method == "inspect" {
			last = "matches:staged:t"
		}
		f.hook = func(call string) error {
			if call == last {
				ctx.remaining = 2
			}
			return nil
		}
		var err error
		if method == "inspect" {
			err = inspect(s, ctx)
		} else {
			var phase string
			phase, err = reconcile(s, ctx)
			if phase != "" {
				t.Fatal("late success published")
			}
		}
		requireFailure(t, err, "canceled", "refused", false, method == "reconcile")
	}
	s, f := fixtureCase(t, traceCases[0])
	cause := errors.Join(nativeRefusal("path_type"), syscall.EIO, context.Canceled)
	f.hook = func(string) error { return cause }
	_, err := reconcile(s, context.Background())
	requireFailure(t, err, "internal", "refused", true, false)
	if !errors.Is(err, syscall.EIO) || !errors.Is(err, cause) {
		t.Fatal("opaque joined internal error downgraded")
	}
	for _, cause := range []error{
		&release.HelperRecoveryFailure{Code: "private\ncode", Phase: "refused", Uncertain: true, Cause: syscall.EIO},
		errors.Join(&release.HelperRecoveryFailure{Code: "move_uncertain", Phase: "refused", Uncertain: true}, syscall.EIO, context.Canceled),
		errors.Join(nativeRefusal("path_type"), &release.HelperRecoveryFailure{Code: "move_uncertain", Phase: "refused", Uncertain: true}, syscall.EIO),
	} {
		s, f := fixtureCase(t, traceCases[0])
		f.hook = func(string) error { return cause }
		_, err := reconcile(s, context.Background())
		requireFailure(t, err, "internal", "refused", true, true)
		if !errors.Is(err, cause) || !errors.Is(err, syscall.EIO) {
			t.Fatal("unknown provenance lost")
		}
	}
}

type cyclicDependency struct{ unwraps int }

func (*cyclicDependency) Error() string { return "private cyclic dependency" }
func (e *cyclicDependency) Unwrap() error {
	e.unwraps++
	if e.unwraps > 128 {
		panic("dependency unwrap exceeded conservative bound")
	}
	return e
}

// Inspect only direct children of bounded join nodes, never follow the cyclic
// dependency's Unwrap or call errors.Is through that dependency graph.
func hasDirectJoinedCause(err, want error) bool {
	pending := []error{err}
	for visited := 0; len(pending) > 0 && visited < 16; visited++ {
		current := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if current == want {
			return true
		}
		if joined, ok := current.(interface{ Unwrap() []error }); ok {
			pending = append(pending, joined.Unwrap()...)
		}
	}
	return false
}

func TestCanceledCyclicAndHugeDependencyGraphsCompleteConservatively(t *testing.T) {
	cycle := &cyclicDependency{}
	large := make([]error, 1024)
	for i := range large {
		large[i] = syscall.EIO
	}
	for name, cause := range map[string]error{"cycle": cycle, "huge join": errors.Join(large...)} {
		t.Run(name, func(t *testing.T) {
			s, runtime := fixtureCase(t, traceCases[0])
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			runtime.hook = func(string) error { cancel(); return cause }
			phase, err := reconcile(s, ctx)
			failure := requireFailure(t, err, "internal", "refused", true, true)
			if phase != "" || !reflect.DeepEqual(runtime.trace, []string{"phase"}) {
				t.Fatal("failed dependency continued")
			}
			if !hasDirectJoinedCause(failure.Cause, cause) || !hasDirectJoinedCause(failure.Cause, context.Canceled) {
				t.Fatal("exact dependency or concurrent cancellation cause lost")
			}
		})
	}
	if cycle.unwraps != 128 {
		t.Fatal("unexpected cyclic traversal count", cycle.unwraps)
	}
}

func TestEveryHistoricalLaunchPhasePreservesPhaseWithoutReplay(t *testing.T) {
	for _, c := range []struct{ phase, pair string }{
		{"verified", "t-s-"}, {"launch_requested", "t-s-"}, {"completed", "t-s-"},
		{"cancelled", "st--"}, {"cancel_launch_requested", "st--"}, {"cancel_completed", "st--"},
		{"rolled_back", "s--x"}, {"rollback_launch_requested", "s--x"}, {"rollback_completed", "s--x"},
	} {
		r := requestFixture()
		f := newRuntime(t, r, c.phase, c.pair)
		s := bind(t, r, f)
		for range 2 {
			if err := inspect(s, context.Background()); err != nil {
				t.Fatal(c.phase, err)
			}
		}
		f.trace = nil
		p, err := reconcile(s, context.Background())
		if p != c.phase || err != nil {
			t.Fatal(c.phase, p, err)
		}
		for _, call := range f.trace {
			if isEffect(call) || call == "fence" {
				t.Fatal("historical phase replay", c.phase, call)
			}
		}
	}
}

func TestFailureAtEveryPortRetainsCauseAndStops(t *testing.T) {
	for _, c := range traceCases {
		for stop := range c.trace {
			t.Run(fmt.Sprintf("%s/%d", c.name, stop), func(t *testing.T) {
				s, f := fixtureCase(t, c)
				cause := errors.New("private runtime failure")
				f.hook = func(string) error {
					if len(f.trace)-1 == stop {
						return cause
					}
					return nil
				}
				p, err := reconcile(s, context.Background())
				uncertain := false
				for _, call := range c.trace[:stop+1] {
					uncertain = uncertain || isEffect(call)
				}
				requireFailure(t, err, "internal", "refused", true, uncertain)
				if p != "" || !errors.Is(err, cause) || !reflect.DeepEqual(f.trace, c.trace[:stop+1]) {
					t.Fatal("failure lost or continued", p, err, f.trace)
				}
				_, err = reconcile(s, context.Background())
				requireFailure(t, err, "recovery_attempt_unknown", "refused", false, true)
			})
		}
	}
}

func TestCancellationAtEveryPortAndFinalSuccess(t *testing.T) {
	for _, c := range traceCases {
		for stop := range c.trace {
			t.Run(fmt.Sprintf("%s/%d", c.name, stop), func(t *testing.T) {
				s, f := fixtureCase(t, c)
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				f.ctx = ctx
				f.hook = func(string) error {
					if len(f.trace)-1 == stop {
						cancel()
					}
					return nil
				}
				p, err := reconcile(s, ctx)
				uncertain := false
				for _, call := range c.trace[:stop+1] {
					uncertain = uncertain || isEffect(call)
				}
				requireFailure(t, err, "canceled", "refused", false, uncertain)
				if p != "" || !errors.Is(err, context.Canceled) || !reflect.DeepEqual(f.trace, c.trace[:stop+1]) {
					t.Fatal("canceled success or continuation", p, err, f.trace)
				}
			})
		}
	}
}

func TestDependencyErrorsWinConcurrentCancellation(t *testing.T) {
	for _, c := range traceCases {
		for stop := range c.trace {
			for _, kind := range []string{"opaque", "refusal", "unknown"} {
				t.Run(fmt.Sprintf("%s/%d/%s", c.name, stop, kind), func(t *testing.T) {
					s, f := fixtureCase(t, c)
					ctx, cancel := context.WithCancel(context.Background())
					defer cancel()
					joined := error(syscall.EIO)
					var cause error = joined
					if kind != "opaque" {
						cause = &release.HelperRecoveryFailure{Code: "source_replaced", Phase: "refused", Uncertain: kind == "unknown", Cause: joined}
					}
					f.hook = func(string) error {
						if len(f.trace)-1 == stop {
							cancel()
							return cause
						}
						return nil
					}
					_, err := reconcile(s, ctx)
					uncertain := kind == "unknown"
					for _, call := range c.trace[:stop+1] {
						uncertain = uncertain || isEffect(call)
					}
					code := "source_replaced"
					if kind == "opaque" {
						code = "internal"
					}
					requireFailure(t, err, code, "refused", kind == "opaque", uncertain)
					if !errors.Is(err, cause) || !errors.Is(err, syscall.EIO) || !errors.Is(err, context.Canceled) {
						t.Fatal("dependency provenance lost", err)
					}
					if !reflect.DeepEqual(f.trace, c.trace[:stop+1]) {
						t.Fatal("continued after dependency error", f.trace)
					}
				})
			}
		}
	}
}

func TestFenceMutationsCannotUsePreflightAsAuthority(t *testing.T) {
	for _, mutate := range []string{"app", "previous", "staged", "failed", "rejected"} {
		t.Run("forward/"+mutate, func(t *testing.T) {
			s, f := fixtureCase(t, traceCases[8])
			if err := inspect(s, context.Background()); err != nil {
				t.Fatal(err)
			}
			f.trace = nil
			f.hook = func(call string) error {
				if call == "fence" {
					switch mutate {
					case "app":
						f.entries[0].build = release.HelperBuild{}
					case "previous":
						f.entries[2].build = release.HelperBuild{}
					case "staged":
						f.entries[1].meta.Present = true
					case "failed":
						f.entries[3].meta.Present = true
					case "rejected":
						f.entries[4].meta.Present = true
					}
				}
				return nil
			}
			_, err := reconcile(s, context.Background())
			requireFailure(t, err, "predecessor_state_unqualified", "refused", false, false)
			for _, call := range f.trace {
				if isEffect(call) {
					t.Fatal("mutated forward pair dispatched", f.trace)
				}
			}
		})
	}
	for _, c := range []traceCase{traceCases[1], traceCases[3], traceCases[5], traceCases[6]} {
		t.Run("identity/"+c.name, func(t *testing.T) {
			s, f := fixtureCase(t, c)
			f.hook = func(call string) error {
				if call == "fence" {
					for i := range f.entries {
						f.entries[i].meta.Identity.Inode += "9"
					}
				}
				return nil
			}
			_, err := reconcile(s, context.Background())
			code := "source_replaced"
			if c.name == "finish preexchange rollback" {
				code = "exchange_precondition"
			}
			requireFailure(t, err, code, "refused", false, true)
			for _, call := range f.trace {
				if strings.HasPrefix(call, "write:") {
					t.Fatal("journal advanced after rejected identity")
				}
			}
		})
	}
}

func TestFailedBytesNeedOnlyOwnedDirectoryInSettledRollback(t *testing.T) {
	for _, phase := range []string{"rollback_started", "rolled_back", "rollback_launch_requested", "rollback_completed"} {
		for _, directory := range []bool{false, true} {
			for _, owned := range []bool{false, true} {
				r := requestFixture()
				f := newRuntime(t, r, phase, "s--x")
				f.entries[3].meta.Directory, f.entries[3].meta.OwnedByEffectiveUser = directory, owned
				s := bind(t, r, f)
				err := inspect(s, context.Background())
				if directory && owned {
					if err != nil {
						t.Fatal(err)
					}
				} else {
					requireFailure(t, err, "recovery_pair", phase, false, false)
				}
				p, err := reconcile(s, context.Background())
				if directory && owned {
					if err != nil || p == "" {
						t.Fatal(p, err)
					}
				} else {
					requireFailure(t, err, "failed_type", phase, false, false)
				}
				for _, call := range f.trace {
					if strings.Contains(call, "failed:") {
						t.Fatal("failed bytes incorrectly authenticated", call)
					}
				}
			}
		}
	}
}

func TestBindingCopiesInputAndEveryOptionalRequestValue(t *testing.T) {
	r := requestFixture()
	presentation := "sidecar-only"
	r.RelaunchPresentation = &presentation
	r.Action = "apply"
	r.Predecessor = &release.HelperPredecessor{Kind: "confirmed_closed", StartedAt: "2026-10-15T12:00:00Z", LastQuitSHA256: strings.Repeat("f", 64), StateIdentity: release.HelperIdentity{Device: "1", Inode: "2"}}
	r.LeaseIdentity = &release.HelperIdentity{Device: "1", Inode: "3"}
	input := []byte("captured")
	f := newRuntime(t, r, "prepared", "st--")
	parser := parserFunc(func(_ context.Context, b []byte) (release.HelperRequest, error) {
		if string(b) != "captured" {
			t.Fatal("wrong capture")
		}
		b[0] = 'X'
		return r, nil
	})
	s, err := Bind(context.Background(), input, parser, f)
	if err != nil || string(input) != "captured" || len(f.trace) != 0 {
		t.Fatal("bind effects/alias", err, f.trace)
	}
	original := copyRequest(r)
	*r.RelaunchPresentation = "changed"
	*r.InstallLocation = "legacy"
	r.Predecessor.Kind = "changed"
	r.LeaseIdentity.Inode = "999"
	r.Source.Version = "changed"
	for range 2 {
		got, err := boundRequest(s, context.Background())
		if err != nil || !reflect.DeepEqual(got, original) {
			t.Fatal("bound values drifted", got, err)
		}
		*got.RelaunchPresentation = "returned changed"
		*got.InstallLocation = "changed"
		got.Predecessor.Kind = "changed"
		got.LeaseIdentity.Inode = "changed"
	}
	if _, err := reconcile(s, context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestOneAttemptSharedAcrossCopiesAndConcurrentCalls(t *testing.T) {
	s, f := fixtureCase(t, traceCases[0])
	copied := *s
	entered, release := make(chan struct{}), make(chan struct{})
	f.hook = func(call string) error {
		if call == "phase" {
			close(entered)
			<-release
		}
		return nil
	}
	var wg sync.WaitGroup
	wg.Add(1)
	var first error
	go func() { defer wg.Done(); _, first = reconcile(s, context.Background()) }()
	<-entered
	for range 16 {
		_, err := reconcile(&copied, context.Background())
		requireFailure(t, err, "recovery_attempt_unknown", "refused", false, true)
	}
	close(release)
	wg.Wait()
	if first != nil || !reflect.DeepEqual(f.trace, traceCases[0].trace) {
		t.Fatal(first, f.trace)
	}
	_, err := reconcile(s, context.Background())
	requireFailure(t, err, "recovery_attempt_unknown", "refused", false, true)
	// Even a pre-canceled call consumes the attempt before checking cancellation.
	s, f = fixtureCase(t, traceCases[0])
	copied = *s
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = reconcile(s, ctx)
	requireFailure(t, err, "canceled", "refused", false, false)
	_, err = reconcile(&copied, context.Background())
	requireFailure(t, err, "recovery_attempt_unknown", "refused", false, true)
	if len(f.trace) != 0 {
		t.Fatal("canceled call reached port", f.trace)
	}
}

func TestInspectRefusalsDoNotConsumeAttemptOrDispatch(t *testing.T) {
	s, _ := fixtureCase(t, traceCases[6])
	for range 2 {
		requireFailure(t, inspect(s, context.Background()), "recovery_pair", "predecessor_saved", false, false)
	}
	p, err := reconcile(s, context.Background())
	if p != "rolled_back" || err != nil {
		t.Fatal(p, err)
	}
}

func TestMalformedDependenciesAndBoundaryErrorsStayClosed(t *testing.T) {
	for _, size := range []int{0, 8193} {
		_, err := Bind(context.Background(), make([]byte, size), parserFunc(func(context.Context, []byte) (release.HelperRequest, error) {
			t.Fatal("out of bound parser")
			return release.HelperRequest{}, nil
		}), &runtimeFixture{})
		requireFailure(t, err, "input", "refused", false, false)
	}
	for _, code := range []string{"input", "acceptance", "canceled", "unavailable", "private detail"} {
		cause := error(&inputapp.Failure{Code: code})
		_, err := Bind(context.Background(), []byte("x"), parserFunc(func(context.Context, []byte) (release.HelperRequest, error) { return release.HelperRequest{}, cause }), &runtimeFixture{})
		want, internal := code, false
		if code == "unavailable" || code == "private detail" {
			want, internal = "internal", true
		}
		requireFailure(t, err, want, "refused", internal, false)
		if !errors.Is(err, cause) {
			t.Fatal("parser cause lost")
		}
	}
	for _, malformed := range []*release.HelperRecoveryFailure{
		{Code: "line\nprivate", Phase: "refused"}, {Code: strings.Repeat("a", 81), Phase: "refused"},
		{Code: "failure", Phase: "private detail"}, {Code: "", Phase: "refused"},
	} {
		s, f := fixtureCase(t, traceCases[0])
		f.hook = func(string) error { return malformed }
		_, err := reconcile(s, context.Background())
		requireFailure(t, err, "internal", "refused", true, false)
		if !errors.Is(err, malformed) {
			t.Fatal("malformed dependency cause lost")
		}
		if malformed.Error() != "helper_recovery_failure" {
			t.Fatal("port Error leaked")
		}
	}
	for _, phase := range []string{"refused", "unknown", "private\nphase"} {
		r := requestFixture()
		f := newRuntime(t, r, phase, "st--")
		s := bind(t, r, f)
		_, err := reconcile(s, context.Background())
		requireFailure(t, err, "internal", "refused", true, false)
		if !reflect.DeepEqual(f.trace, []string{"phase"}) {
			t.Fatal("invalid phase continued")
		}
	}
}

// The release updater's classification of a recovery failure, row for row
// the former boot cases.
func TestFailureClassifiesForTheUpdater(t *testing.T) {
	var none *Failure
	for _, c := range []struct {
		name        string
		f           *Failure
		unknown     bool
		phase, code string
		ok          bool
	}{
		{"clean", &Failure{Phase: "prepared", Code: "recovery_pair"}, false, "prepared", "recovery_pair", true},
		{"internal", &Failure{Phase: "prepared", Code: "recovery_pair", Internal: true}, true, "", "", false},
		{"uncertain", &Failure{Phase: "prepared", Code: "recovery_pair", Uncertain: true}, true, "", "", false},
		{"typed-nil", none, true, "", "", false},
	} {
		phase, code, ok := c.f.UpdaterRefusal()
		outcomePhase, outcomeCode, outcome := c.f.UpdaterOutcome()
		if c.f.UpdaterUnknown() != c.unknown || phase != c.phase || code != c.code || ok != c.ok || outcomePhase != phase || outcomeCode != code || outcome != ok {
			t.Fatalf("%s: unknown %v refusal %q %q %v outcome %q %q %v", c.name, c.f.UpdaterUnknown(), phase, code, ok, outcomePhase, outcomeCode, outcome)
		}
	}
	// A recovery failure is never an execution log code.
	if _, logs := any(&Failure{Code: "x"}).(interface{ UpdaterLogCode() (string, bool) }); logs {
		t.Fatal("recovery failure carries an execution log code")
	}
}

// Policies adapts this owner without returning a typed-nil service: a refused
// construction is the owner's own error with a nil interface.
func TestPoliciesAdaptTheOriginalOwner(t *testing.T) {
	ctx := context.Background()
	r := requestFixture()
	runtime := newRuntime(t, r, "prepared", "s----")
	inspection, err := Policies{}.Observe(ctx, r, runtime)
	if err != nil || inspection == nil {
		t.Fatal(inspection, err)
	}
	reconciliation, err := Policies{}.Bind(ctx, r, runtime)
	if err != nil || reconciliation == nil {
		t.Fatal(reconciliation, err)
	}
	if inspection, err = (Policies{}).Observe(ctx, r, nil); inspection != nil || err == nil {
		t.Fatalf("nil observation: %v %v", inspection, err)
	} else if f, ok := err.(*Failure); !ok || !f.Internal {
		t.Fatalf("error %#v", err)
	}
	if reconciliation, err = (Policies{}).Bind(ctx, r, nil); reconciliation != nil || err == nil {
		t.Fatalf("nil runtime: %v %v", reconciliation, err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if inspection, err = (Policies{}).Observe(canceled, r, runtime); inspection != nil || err == nil {
		t.Fatalf("canceled: %v %v", inspection, err)
	} else if f, ok := err.(*Failure); !ok || f.Code != "canceled" {
		t.Fatalf("canceled error %#v", err)
	}
}

// An observation-only service must refuse mutation without touching a port.
type capturedObservation struct{ calls int }

func (o *capturedObservation) ReadPhase(context.Context) (string, error) { o.calls++; return "", nil }
func (o *capturedObservation) Entries(context.Context) (client.HelperRecoveryEntries, error) {
	o.calls++
	return client.HelperRecoveryEntries{}, nil
}
func (o *capturedObservation) MatchesTree(context.Context, client.HelperRecoveryEntry, release.HelperBuild) (bool, error) {
	o.calls++
	return false, nil
}
func (o *capturedObservation) VerifyTree(context.Context, client.HelperRecoveryEntry, release.HelperBuild) error {
	o.calls++
	return nil
}
func TestCapturedObservationCannotBecomeRecoveryWriter(t *testing.T) {
	observer := &capturedObservation{}
	service, err := ObserveCaptured(context.Background(), release.HelperRequest{Action: "recover"}, observer)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		phase, err := reconcile(service, context.Background())
		if phase != "" || err == nil || observer.calls != 0 {
			t.Fatal("read-only observer supplied mutation", phase, err, observer.calls)
		}
	}
}

// The execution owner reaches recovery only through the port interfaces: the
// written phase passes through, and a failed attempt yields no phase.
func TestPoliciesOwnersInspectAndReconcileThroughThePorts(t *testing.T) {
	ctx := context.Background()
	r := requestFixture()
	runtime := newRuntime(t, r, "prepared", "s----")
	want := newRuntime(t, r, "prepared", "s----")
	direct := bind(t, r, want)
	inspection, err := Policies{}.Observe(ctx, r, runtime)
	if err != nil {
		t.Fatal(err)
	}
	if err, wantErr := inspection.Inspect(ctx), inspect(direct, ctx); outcome("", err) != outcome("", wantErr) || !reflect.DeepEqual(runtime.trace, want.trace) {
		t.Fatal(err, wantErr, runtime.trace, want.trace)
	}
	runtime, want = newRuntime(t, r, "prepared", "st---"), newRuntime(t, r, "prepared", "st---")
	reconciliation, err := Policies{}.Bind(ctx, r, runtime)
	if err != nil {
		t.Fatal(err)
	}
	direct = bind(t, r, want)
	phase, err := reconciliation.Reconcile(ctx)
	wantPhase, wantErr := reconcile(direct, ctx)
	if phase != "cancelled" || phase != wantPhase || outcome(phase, err) != outcome(wantPhase, wantErr) || !reflect.DeepEqual(runtime.trace, want.trace) {
		t.Fatal(phase, err, wantPhase, wantErr, runtime.trace, want.trace)
	}
	phase, err = reconciliation.Reconcile(ctx)
	if phase != "" {
		t.Fatal("a consumed attempt returned a phase", phase)
	}
	requireFailure(t, err, "recovery_attempt_unknown", "refused", false, true)
}

func boundRequest(s *Service, ctx context.Context) (release.HelperRequest, error) {
	result, err := s.Request(ctx, RequestQuery{})
	if (result == nil) == (err == nil) {
		panic("request result and error disagree")
	}
	if err != nil {
		return release.HelperRequest{}, err
	}
	return result.Request, nil
}

func inspect(s *Service, ctx context.Context) error {
	result, err := s.Inspect(ctx, InspectQuery{})
	if (result == nil) == (err == nil) {
		panic("inspection result and error disagree")
	}
	return err
}

func reconcile(s *Service, ctx context.Context) (string, error) {
	result, err := s.Reconcile(ctx, ReconcileCommand{})
	if (result == nil) == (err == nil) {
		panic("reconciliation result and error disagree")
	}
	if err != nil {
		return "", err
	}
	return result.Phase, nil
}

// The parser's refusal is matched only as the direct value it returns: a
// wrapped or joined one stays internal. The cause keeps the parser error and
// a concurrent cancellation, which does not replace the parser's code.
func TestBindClassifiesTheParserFailure(t *testing.T) {
	typed := func(code string) error { return &inputapp.Failure{Code: code} }
	for _, c := range []struct {
		name     string
		err      error
		code     string
		internal bool
	}{
		{"input", typed("input"), "input", false},
		{"acceptance", typed("acceptance"), "acceptance", false},
		{"canceled", typed("canceled"), "canceled", false},
		{"unavailable", typed("unavailable"), "internal", true},
		{"unknown", typed("private detail"), "internal", true},
		{"wrapped", fmt.Errorf("private: %w", typed("input")), "internal", true},
		{"joined", errors.Join(typed("input"), errors.New("private")), "internal", true},
		{"same input text", errors.New("input"), "internal", true},
		{"same acceptance text", errors.New("acceptance"), "internal", true},
		{"same canceled text", errors.New("canceled"), "internal", true},
		{"declined", declinedRefusal{"refused", false}, "internal", true},
		{"other phase", declinedRefusal{"applied", true}, "internal", true},
		{"nil", nil, "", false},
	} {
		for _, canceled := range []bool{false, true} {
			ctx, cancel := context.WithCancel(context.Background())
			s, err := Bind(ctx, []byte("raw"), parserFunc(func(context.Context, []byte) (release.HelperRequest, error) {
				if canceled {
					cancel()
				}
				return requestFixture(), c.err
			}), &runtimeFixture{})
			cancel()
			if c.err == nil && !canceled {
				if err != nil || s == nil {
					t.Fatalf("%s: bound %v %v", c.name, s, err)
				}
				continue
			}
			code, internal := c.code, c.internal
			if c.err == nil {
				code = "canceled"
			}
			f := requireFailure(t, err, code, "refused", internal, false)
			if s != nil || c.err != nil && !errors.Is(f, c.err) || errors.Is(f, context.Canceled) != canceled {
				t.Fatalf("%s: canceled=%t cause %v", c.name, canceled, f.Cause)
			}
		}
	}
}

// declinedRefusal names a known code without being a confirmed refusal.
type declinedRefusal struct {
	phase string
	valid bool
}

func (declinedRefusal) Error() string { return "input" }
func (r declinedRefusal) UpdaterRefusal() (phase, code string, ok bool) {
	return r.phase, "input", r.valid
}
