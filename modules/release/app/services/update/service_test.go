package update

import (
	"context"
	"errors"
	"fmt"
	"github.com/legrch/farol/modules/release/app/ports/client"
	release "github.com/legrch/farol/modules/release/domain"
	updaterdomain "github.com/legrch/farol/modules/release/domain/updater"
	"strings"
	"sync"
	"testing"
	"time"
)

// This runtime is a policy double. It supplies no GitHub, filesystem, helper,
// package, process, installed-app or active-work evidence.
type runtimeFixture struct {
	mu        sync.Mutex
	calls     []string
	reconcile func(context.Context) (*client.Restored, error)
	discover  func(context.Context) (*client.Discovery, error)
	download  func(context.Context) (*client.Archive, error)
	retain    func(client.Archive) error
	apply     func(context.Context, client.Archive) (*client.Handoff, error)
	restore   func(context.Context, client.Action) (*client.Handoff, error)
	cancel    func()
}

func (f *runtimeFixture) record(call string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, call)
}
func (f *runtimeFixture) trace() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}
func (f *runtimeFixture) count(call string) int {
	n := 0
	for _, c := range f.trace() {
		if c == call {
			n++
		}
	}
	return n
}
func (f *runtimeFixture) Reconcile(ctx context.Context) (*client.Restored, error) {
	f.record("reconcile")
	if f.reconcile != nil {
		return f.reconcile(ctx)
	}
	return &client.Restored{}, nil
}
func (f *runtimeFixture) Discover(ctx context.Context) (*client.Discovery, error) {
	f.record("discover")
	if f.discover != nil {
		return f.discover(ctx)
	}
	return &client.Discovery{Available: true}, nil
}
func (f *runtimeFixture) Download(ctx context.Context) (*client.Archive, error) {
	f.record("download")
	if f.download != nil {
		return f.download(ctx)
	}
	a := staged()
	return &a, nil
}
func (f *runtimeFixture) Retain(a client.Archive) error {
	f.record("retain")
	if f.retain != nil {
		return f.retain(a)
	}
	return nil
}
func (f *runtimeFixture) Apply(ctx context.Context, a client.Archive) (*client.Handoff, error) {
	f.record("apply")
	if f.apply != nil {
		return f.apply(ctx, a)
	}
	return &client.Handoff{Decision: client.DecisionAccepted}, nil
}
func (f *runtimeFixture) Restore(ctx context.Context, a client.Action) (*client.Handoff, error) {
	if a == client.ActionRecover {
		f.record("recover")
	} else {
		f.record("rollback")
	}
	if f.restore != nil {
		return f.restore(ctx, a)
	}
	return &client.Handoff{Decision: client.DecisionAccepted}, nil
}
func (f *runtimeFixture) CancelPending() {
	f.record("cancel")
	if f.cancel != nil {
		f.cancel()
	}
}

type clockFixture struct{ now int64 }

func (f *clockFixture) NowMilliseconds() int64 { return f.now }
func staged() client.Archive {
	return client.Archive{Handle: "private-retained-archive", Version: "0.1.9-owner.beta.1", BuildID: strings.Repeat("b", 64), SHA256: strings.Repeat("a", 64)}
}
func fixture() (*Service, *runtimeFixture, *clockFixture) {
	r := &runtimeFixture{}
	c := &clockFixture{now: 1000}
	return New(r, c, &sync.Mutex{}), r, c
}
func snapshot(t *testing.T, s *Service) View {
	t.Helper()
	r, err := s.Status(context.Background(), StatusQuery{})
	if err != nil || r == nil {
		t.Fatalf("status: %v", err)
	}
	return r.View
}
func initialize(t *testing.T, s *Service) {
	t.Helper()
	r, err := s.Initialize(context.Background(), InitializeCommand{})
	if err != nil || r == nil {
		t.Fatalf("initialize: %v", err)
	}
}
func check(t *testing.T, s *Service, manual bool) {
	t.Helper()
	r, err := s.Check(context.Background(), CheckCommand{Manual: manual})
	if err != nil || r == nil {
		t.Fatalf("check: %v", err)
	}
}
func wait(t *testing.T, c <-chan struct{}) {
	t.Helper()
	select {
	case <-c:
	case <-time.After(3 * time.Second):
		t.Fatal("fixture rendezvous timed out")
	}
}

// selfCaused is its own cause: a walk that follows it never ends by itself.
type selfCaused struct{}

func (*selfCaused) Error() string   { return "self caused" }
func (c *selfCaused) Unwrap() error { return c }

func within[T any](t *testing.T, run func() T) T {
	t.Helper()
	done := make(chan T, 1)
	go func() { done <- run() }()
	select {
	case v := <-done:
		return v
	case <-time.After(10 * time.Second):
		t.Fatal("the failure walk did not end")
		panic("unreachable")
	}
}

// A refusal lowers the caller's default only when the whole error is that
// refusal. Its code is kept beside anything else, its certainty is not.
func TestAJoinedRefusalNeverLowersUncertainty(t *testing.T) {
	no, yes := false, true
	clean := &release.Refusal{Code: "UPDATE_CLEAN", RecoveryRequired: &no}
	held := &release.Refusal{Code: "UPDATE_HELD", RecoveryRequired: &yes}
	silent := &release.Refusal{Code: "UPDATE_SILENT"}
	var typedNil *release.Refusal
	foreign := errors.New("private cleanup")
	for _, c := range []struct {
		name      string
		err       error
		uncertain bool
		code      string
		required  bool
	}{
		{"alone lowers", clean, true, "UPDATE_CLEAN", false},
		{"wrapped lowers", fmt.Errorf("w: %w", fmt.Errorf("w: %w", clean)), true, "UPDATE_CLEAN", false},
		{"alone raises", held, false, "UPDATE_HELD", true},
		{"alone silent", silent, true, "UPDATE_SILENT", true},
		{"before a foreign cause", errors.Join(clean, foreign), true, "UPDATE_CLEAN", true},
		{"after a foreign cause", errors.Join(foreign, clean), true, "UPDATE_CLEAN", true},
		{"before a foreign cause, certain default", errors.Join(clean, foreign), false, "UPDATE_CLEAN", false},
		{"two verbs", fmt.Errorf("%w and %w", clean, foreign), true, "UPDATE_CLEAN", true},
		{"a join of one", errors.Join(clean), true, "UPDATE_CLEAN", true},
		{"two clean refusals", errors.Join(clean, clean), true, "UPDATE_CLEAN", true},
		{"two clean refusals, certain default", errors.Join(clean, clean), false, "UPDATE_CLEAN", false},
		{"a later refusal holds", errors.Join(clean, held), false, "UPDATE_CLEAN", true},
		{"an earlier refusal holds", errors.Join(held, clean), false, "UPDATE_HELD", true},
		{"an invalid code still holds", &release.Refusal{Code: "private text", RecoveryRequired: &yes}, false, "UPDATE_FALLBACK", true},
		{"typed nil", typedNil, false, "UPDATE_FALLBACK", true},
		{"typed nil first", errors.Join(typedNil, clean), true, "UPDATE_FALLBACK", true},
		{"cycle", &selfCaused{}, false, "UPDATE_FALLBACK", true},
		{"refusal beside a cycle", errors.Join(clean, &selfCaused{}), false, "UPDATE_CLEAN", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := within(t, func() release.Failure { return classified(c.err, "UPDATE_FALLBACK", c.uncertain) })
			if want := (release.Failure{Code: c.code, RecoveryRequired: c.required}); got != want {
				t.Fatalf("got %+v, want %+v", got, want)
			}
		})
	}
}

// A cause that itself reports an unknown outcome is stronger than the caller's
// default and than any clean refusal beside or inside it.
func TestAnExplicitUnknownCauseRequiresRecovery(t *testing.T) {
	no := false
	clean := &release.Refusal{Code: "UPDATE_CLEAN", RecoveryRequired: &no}
	var typedNil *updaterdomain.Failure
	for _, c := range []struct {
		name string
		err  error
	}{
		{"beside", errors.Join(clean, updaterdomain.Fail(nil, true, clean))},
		{"before", errors.Join(updaterdomain.Fail(nil, true, clean), clean)},
		{"around", updaterdomain.Fail(nil, true, clean)},
		{"single wrapper", &release.HelperRecoveryFailure{Uncertain: true, Cause: clean}},
		{"cleanup probe", errors.Join(clean, &release.ProcessProbeFailure{Kind: release.ProcessProbeCleanupUnknown})},
		{"typed nil beside", errors.Join(clean, typedNil)},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, r, _ := fixture()
			r.discover = func(context.Context) (*client.Discovery, error) { return nil, c.err }
			initialize(t, s)
			check(t, s, false)
			if v := snapshot(t, s); v.Code != "UPDATE_CLEAN" || !v.RecoveryRequired {
				t.Fatalf("view %+v", v)
			}
		})
	}
}
