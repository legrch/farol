package update

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/modules/release/app/port"
)

// This runtime is a policy double. It supplies no GitHub, filesystem, helper,
// package, process, installed-app or active-work evidence.
type runtimeFixture struct {
	mu        sync.Mutex
	calls     []string
	reconcile func(context.Context) (*port.Restored, error)
	discover  func(context.Context) (*port.Discovery, error)
	download  func(context.Context) (*port.Archive, error)
	retain    func(port.Archive) error
	apply     func(context.Context, port.Archive) (*port.Handoff, error)
	restore   func(context.Context, port.Action) (*port.Handoff, error)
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
func (f *runtimeFixture) Reconcile(ctx context.Context) (*port.Restored, error) {
	f.record("reconcile")
	if f.reconcile != nil {
		return f.reconcile(ctx)
	}
	return &port.Restored{}, nil
}
func (f *runtimeFixture) Discover(ctx context.Context) (*port.Discovery, error) {
	f.record("discover")
	if f.discover != nil {
		return f.discover(ctx)
	}
	return &port.Discovery{Available: true}, nil
}
func (f *runtimeFixture) Download(ctx context.Context) (*port.Archive, error) {
	f.record("download")
	if f.download != nil {
		return f.download(ctx)
	}
	a := staged()
	return &a, nil
}
func (f *runtimeFixture) Retain(a port.Archive) error {
	f.record("retain")
	if f.retain != nil {
		return f.retain(a)
	}
	return nil
}
func (f *runtimeFixture) Apply(ctx context.Context, a port.Archive) (*port.Handoff, error) {
	f.record("apply")
	if f.apply != nil {
		return f.apply(ctx, a)
	}
	return &port.Handoff{Decision: port.Accepted}, nil
}
func (f *runtimeFixture) Restore(ctx context.Context, a port.Action) (*port.Handoff, error) {
	if a == port.Recover {
		f.record("recover")
	} else {
		f.record("rollback")
	}
	if f.restore != nil {
		return f.restore(ctx, a)
	}
	return &port.Handoff{Decision: port.Accepted}, nil
}
func (f *runtimeFixture) CancelPending() {
	f.record("cancel")
	if f.cancel != nil {
		f.cancel()
	}
}

type clockFixture struct{ now int64 }

func (f *clockFixture) NowMilliseconds() int64 { return f.now }
func staged() port.Archive {
	return port.Archive{Handle: "private-retained-archive", Version: "0.1.9-owner.beta.1", BuildID: strings.Repeat("b", 64), SHA256: strings.Repeat("a", 64)}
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
