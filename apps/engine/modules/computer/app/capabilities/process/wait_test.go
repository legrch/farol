package process

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// All children, completions, authorities and outputs are in-memory doubles.
// These tests qualify no OS child, filesystem, provider or stored publication.
type ownedCompletionDouble struct {
	*terminalChildDouble
	handle       string
	waits        atomic.Int32
	wait         func(context.Context) error
	beforeRead   func()
	beforeCancel func()
	readError    error
	nilRead      bool
	cancelStatus process.CancelStatus
	gate         *sync.Mutex
}

func (c *ownedCompletionDouble) Handle() string { return c.handle }

func (c *ownedCompletionDouble) outsideGate() {
	if !c.gate.TryLock() {
		panic("owned lifecycle call under app gate")
	}
	c.gate.Unlock()
}

func (c *ownedCompletionDouble) WaitForCompletion(ctx context.Context) error {
	c.outsideGate()
	c.waits.Add(1)
	if c.wait != nil {
		return c.wait(ctx)
	}
	return nil
}

func (c *ownedCompletionDouble) Read(ctx context.Context, w process.Window) (*process.Observation, error) {
	c.outsideGate()
	if c.beforeRead != nil {
		c.beforeRead()
	}
	if c.readError != nil || c.nilRead {
		c.reads++
		return nil, c.readError
	}
	return c.terminalChildDouble.Read(ctx, w)
}

func (c *ownedCompletionDouble) Cancel(context.Context) (*clientport.CancelReceipt, error) {
	c.outsideGate()
	c.cancels++
	if c.beforeCancel != nil {
		c.beforeCancel()
	}
	return &clientport.CancelReceipt{
		Handle: c.handle,
		Status: c.cancelStatus,
	}, nil
}

type ownedLaunchDouble struct {
	seal  process.Seal
	child clientport.Child
	calls int
	after func()
}

// MatchesPolicy finds the policy of every snapshot unchanged.
func (*ownedLaunchDouble) MatchesPolicy(authority.Snapshot) bool { return true }

func (p *ownedLaunchDouble) Seal() process.Seal { return p.seal }

func (p *ownedLaunchDouble) Spawn(ctx context.Context, r clientport.Spawn) (clientport.Child, error) {
	if err := r.Check(ctx); err != nil {
		return nil, err
	}
	p.calls++
	if p.after != nil {
		p.after()
	}
	return p.child, nil
}

type ownedExecutionDouble struct {
	*startedExecution
	accesses int
	closed   bool
}

func (e *ownedExecutionDouble) Binding() authority.Binding {
	e.accesses++
	return e.startedExecution.Binding()
}

func (e *ownedExecutionDouble) Deadline() time.Time {
	e.accesses++
	return e.startedExecution.Deadline()
}

func (e *ownedExecutionDouble) WithSnapshot(ctx context.Context, params repoport.WithSnapshotParams) error {
	p := params.ParticipantID
	inspect := params.Inspect

	e.accesses++
	if e.closed {
		return fail("PROCESS_ADMISSION_UNAVAILABLE", false)
	}
	return e.startedExecution.WithSnapshot(ctx, repoport.WithSnapshotParams{
		ParticipantID: p,
		Inspect:       inspect,
	})
}

type ownedFixture struct {
	s      *live
	child  *ownedCompletionDouble
	launch *ownedLaunchDouble
	lease  *ownedExecutionDouble
	clock  *testClock
	r      *reservation
}

func newOwnedFixture(t *testing.T, stdout, stderr []byte, startChild bool) ownedFixture {
	t.Helper()
	_, clock, e, r, p := setup(t)
	gate := &sync.Mutex{}
	child := &ownedCompletionDouble{
		terminalChildDouble: &terminalChildDouble{
			stdout: stdout,
			stderr: stderr,
		},
		handle:       "owned-child",
		gate:         gate,
		cancelStatus: process.CancelStatusRequested,
	}
	launch := &ownedLaunchDouble{
		seal:  p.seal,
		child: child,
	}
	lease := &ownedExecutionDouble{startedExecution: e}
	s, err := opened("operation", connectorScopeDouble(), lease, launch, r, gate, clock)
	if err != nil {
		t.Fatal(err)
	}
	if startChild {
		start(t, s)
	}
	return ownedFixture{s, child, launch, lease, clock, r}
}

// waitOwned is one completion wait.
func waitOwned(t *testing.T, ctx context.Context, s *live) error {
	t.Helper()
	return s.Wait(ctx)
}

func completeOwned(t *testing.T, f ownedFixture) {
	t.Helper()
	if err := waitOwned(t, context.Background(), f.s); err != nil {
		t.Fatal(err)
	}
}

func refuseOwned(t *testing.T, s *live) error {
	t.Helper()
	out, err := s.Capture(context.Background())
	if out != nil || err == nil {
		t.Fatal("private retention escaped without known complete ownership", out, err)
	}
	return err
}

// Paged output, clocks, authority and physical roots are explicit doubles.
// No process, native filesystem, persistence or provider qualification here.
type terminalChildDouble struct {
	stdout    []byte
	stderr    []byte
	reads     int
	cancels   int
	pageBytes int
	running   bool
	mutate    func(int, *process.Observation)
}

func (*terminalChildDouble) Handle() string { return "owned-child" }

func (c *terminalChildDouble) Cancel(context.Context) (*clientport.CancelReceipt, error) {
	c.cancels++
	return nil, &domain.NativeFailure{Unknown: true}
}

func (c *terminalChildDouble) Read(_ context.Context, w process.Window) (*process.Observation, error) {
	c.reads++
	limit := c.pageBytes
	if limit == 0 {
		limit = windowBytes
	}
	window := func(data []byte, offset uint64) []byte {
		if offset > uint64(len(data)) {
			return nil
		}
		end := min(offset+uint64(limit), uint64(len(data)))
		return data[offset:end]
	}
	code := 4
	out := &process.Observation{
		Handle:            c.Handle(),
		Root:              process.RootExited,
		Waited:            true,
		ExitCode:          &code,
		GroupCleanup:      process.CleanupConfirmed,
		DescendantCleanup: process.CleanupConfirmed,
		OutputDrained:     true,
		Stdout:            window(c.stdout, w.StdoutOffset),
		Stderr:            window(c.stderr, w.StderrOffset),
		StdoutOffset:      w.StdoutOffset,
		StderrOffset:      w.StderrOffset,
		StdoutBytes:       uint64(len(c.stdout)),
		StderrBytes:       uint64(len(c.stderr)),
	}
	out.StdoutNext, out.StderrNext = w.StdoutOffset+uint64(len(out.Stdout)), w.StderrOffset+uint64(len(out.Stderr))
	if c.running {
		out.Root, out.Waited, out.ExitCode = process.RootRunning, false, nil
		out.GroupCleanup, out.DescendantCleanup, out.OutputDrained = process.CleanupPending, process.CleanupPending, false
	}
	if c.mutate != nil {
		c.mutate(c.reads, out)
	}
	return out, nil
}

func TestOwnedCompletionMissingUnknownAndCancelledNeverRetry(t *testing.T) {
	for _, fault := range []string{"missing", "unknown", "raw-error", "refused", "cancelled", "late-cancel"} {
		t.Run(fault, func(t *testing.T) {
			f := newOwnedFixture(t, nil, nil, false)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if fault == "missing" {
				f.launch.child = f.child.terminalChildDouble
			} else {
				f.child.wait = func(context.Context) error {
					switch fault {
					case "unknown":
						return &domain.NativeFailure{Unknown: true}
					case "raw-error":
						return errors.New("unknown notification")
					case "refused":
						return &domain.NativeFailure{}
					case "cancelled":
						cancel()
						return ctx.Err()
					case "late-cancel":
						cancel()
						return nil
					}
					return nil
				}
			}
			start(t, f.s)
			if err := waitOwned(t, ctx, f.s); err == nil {
				t.Fatal("failed notification recorded as completion")
			}
			f.child.wait = nil
			if err := waitOwned(t, context.Background(), f.s); err == nil || f.s.completed || f.s.terminal {
				t.Fatal("notification was retried or inferred")
			}
			refuseOwned(t, f.s)
			want := int32(1)
			if fault == "missing" {
				want = 0
			}
			if f.child.waits.Load() != want || f.child.reads != 0 || f.child.cancels != 0 || f.launch.calls != 1 || f.r.calls != 1 {
				t.Fatal("failed notification caused IO or another attempt")
			}
		})
	}
}

// A failed notification answers every later call with the same code, without
// another wait.
func TestOwnedCompletionRepeatsItsFailureCode(t *testing.T) {
	for _, c := range []struct {
		fault string
		code  string
		wait  func(context.CancelFunc) error
	}{
		{"missing", "PROCESS_COMPLETION_UNAVAILABLE", nil},
		{"unknown", "PROCESS_OUTCOME_UNKNOWN", func(context.CancelFunc) error { return &domain.NativeFailure{Unknown: true} }},
		{"refused", "PROCESS_NATIVE_REFUSED", func(context.CancelFunc) error { return &domain.NativeFailure{} }},
		{"late-cancel", "PROCESS_CANCELLED", func(cancel context.CancelFunc) error { cancel(); return nil }},
	} {
		t.Run(c.fault, func(t *testing.T) {
			f := newOwnedFixture(t, nil, nil, false)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if c.wait == nil {
				f.launch.child = f.child.terminalChildDouble
			} else {
				f.child.wait = func(context.Context) error { return c.wait(cancel) }
			}
			start(t, f.s)
			for _, call := range []context.Context{ctx, context.Background()} {
				if err := waitOwned(t, call, f.s); err == nil || err.Error() != c.code {
					t.Fatal(c.code, err)
				}
			}
		})
	}
}

func TestOwnedCompletionPendingDoesNotStartAnotherWait(t *testing.T) {
	f := newOwnedFixture(t, nil, nil, true)
	entered, release := make(chan struct{}), make(chan struct{})
	f.child.wait = func(context.Context) error { close(entered); <-release; return nil }
	result := make(chan error, 1)
	go func() { result <- waitOwned(t, context.Background(), f.s) }()
	<-entered
	if err := waitOwned(t, context.Background(), f.s); err == nil || err.Error() != "PROCESS_COMPLETION_PENDING" {
		t.Fatal("second completion caller did not fence the pending wait", err)
	}
	refuseOwned(t, f.s)
	close(release)
	if err := <-result; err != nil || f.child.waits.Load() != 1 || f.child.reads != 0 {
		t.Fatal("pending wait reissued notification", err)
	}
}

func TestOwnedCompletionLostStartDisclosureStillUsesRetainedChild(t *testing.T) {
	f := newOwnedFixture(t, []byte("known bytes"), nil, false)
	f.launch.after = func() { f.lease.closed = true }
	if out, err := f.s.Dispatch(context.Background()); out != "" || err == nil || !f.s.started || f.s.child != f.child {
		t.Fatal("fixture did not retain child after lost disclosure", err)
	}
	accesses := f.lease.accesses
	completeOwned(t, f)
	out, err := f.s.Capture(context.Background())
	if err != nil || out == nil || string(out.Observation.Stdout) != "known bytes" || f.lease.accesses != accesses || f.child.waits.Load() != 1 || f.launch.calls != 1 || f.r.calls != 1 {
		t.Fatal("lost Start disclosure blocked internal collection or renewed access", err)
	}
}

func TestOwnedCompletionWithoutKnownStartedChildRefuses(t *testing.T) {
	for _, fault := range []string{"not-started", "pending", "lost-child", "start-refusal", "uncertain", "cancelled-context"} {
		t.Run(fault, func(t *testing.T) {
			f := newOwnedFixture(t, nil, nil, fault != "not-started")
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch fault {
			case "pending":
				f.s.pending = true
			case "lost-child":
				f.s.child = nil
			case "start-refusal":
				f.s.refusal = fail("PROCESS_OUTCOME_UNKNOWN", true)
			case "uncertain":
				f.s.uncertain = true
			case "cancelled-context":
				cancel()
			}
			if err := waitOwned(t, ctx, f.s); err == nil || f.child.waits.Load() != 0 {
				t.Fatal("completion inferred a missing or fenced start")
			}
			refuseOwned(t, f.s)
		})
	}
}

func TestOwnedCompletionAllowsPendingCancelButCaptureWaitsForACK(t *testing.T) {
	f := newOwnedFixture(t, []byte("cancelled bytes"), nil, true)
	f.child.mutate = func(_ int, out *process.Observation) { out.CancelRequested = true }
	f.child.beforeCancel = func() {
		completeOwned(t, f)
		if err := refuseOwned(t, f.s); err.Error() != "PROCESS_CANCEL_PENDING" || f.child.reads != 0 || f.s.uncertain {
			t.Fatal("pending cancel blocked completion or escaped retention fence", err)
		}
	}
	if _, err := f.s.Stop(context.Background(), "owned-child"); err != nil {
		t.Fatal(err)
	}
	out, err := f.s.Capture(context.Background())
	if err != nil || out == nil || !out.Observation.CancelRequested || f.child.cancels != 1 || f.child.waits.Load() != 1 {
		t.Fatal("known cancel ACK could not collect fully confirmed terminal facts", err)
	}
}

type uncomparableOwnedChild struct {
	*ownedCompletionDouble
	values []byte
}

type interfaceOwnedChild struct {
	*ownedCompletionDouble
	value any
}

func TestOwnedCompletionUnverifiableChildIdentityFailsClosed(t *testing.T) {
	for _, fault := range []string{"slice", "interface-slice", "typed-nil"} {
		t.Run(fault, func(t *testing.T) {
			f := newOwnedFixture(t, nil, nil, true)
			switch fault {
			case "slice":
				f.s.child = uncomparableOwnedChild{f.child, []byte("value")}
			case "interface-slice":
				f.s.child = interfaceOwnedChild{f.child, []byte("value")}
			case "typed-nil":
				f.s.child = (*ownedCompletionDouble)(nil)
			}
			unknown(t, waitOwned(t, context.Background(), f.s))
			refuseOwned(t, f.s)
			if f.child.waits.Load() != 0 || f.child.reads != 0 || !f.s.uncertain {
				t.Fatal("unverifiable identity touched completion or output")
			}
		})
	}
}

func TestOwnedCompletionKnownOnceIsNotTerminalProof(t *testing.T) {
	f := newOwnedFixture(t, nil, nil, true)
	f.child.running = true
	accesses := f.lease.accesses
	completeOwned(t, f)
	completeOwned(t, f)
	if !f.s.completed || f.s.terminal || f.child.waits.Load() != 1 || f.child.reads != 0 || f.child.cancels != 0 ||
		f.lease.accesses != accesses || f.launch.calls != 1 || f.r.calls != 1 {
		t.Fatal("completion inferred terminal state, admission or another effect")
	}
	unknown(t, refuseOwned(t, f.s))
	if !f.s.uncertain || f.s.terminal {
		t.Fatal("notification turned running output into terminal proof")
	}
}
