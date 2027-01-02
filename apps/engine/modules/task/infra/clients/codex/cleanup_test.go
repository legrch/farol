package codex

import (
	"context"
	"errors"
	"io"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	boundaryclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/boundary"
	selectionclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/selection"
)

func TestSourceOnlyFailedConnectionNeverRelaunches(t *testing.T) {
	for _, mode := range []string{"launch", "initialize", "cleanup"} {
		t.Run(mode, func(t *testing.T) {
			c, f := newFixture(t)
			if mode == "launch" {
				f.launchError = true
			} else if mode == "initialize" {
				f.badHandshake = true
			} else {
				f.waitUnknown = true
			}
			_, _ = c.Supports(context.Background(), c.selection.Binding)
			_ = c.Close(context.Background())
			_, _ = c.Supports(context.Background(), c.selection.Binding)
			if f.launches.Load() != 1 {
				t.Fatal("client relaunched after failure/close")
			}
			if mode == "cleanup" {
				if err := c.Close(context.Background()); !errors.Is(err, domain.ErrUnknown) {
					t.Fatal("missing cleanup proof accepted")
				}
			}
		})
	}
}

// Pure CPU original-launch/cleanup interleavings. The controlled Process has no
// native child or socket; the authority cases use the existing net.Pipe script.
// These tests do not qualify native termination, exit, accounts or providers.
type clientCloseProcess struct {
	closes      atomic.Int32
	waits       atomic.Int32
	reads       atomic.Int32
	writes      atomic.Int32
	closeCalled chan struct{}
	exited      chan struct{}
	closeGate   chan struct{}
	closeErr    error
	waitErr     error
	autoExit    bool
	waitContext chan context.Context
	knownExit   bool
	signalOnce  sync.Once
	exitOnce    sync.Once
}

func newClientCloseProcess() *clientCloseProcess {
	return &clientCloseProcess{
		closeCalled: make(chan struct{}),
		exited:      make(chan struct{}),
	}
}

func (p *clientCloseProcess) Read([]byte) (int, error) {
	p.reads.Add(1)
	return 0, io.ErrClosedPipe
}

func (p *clientCloseProcess) Write([]byte) (int, error) {
	p.writes.Add(1)
	return 0, io.ErrClosedPipe
}

func (p *clientCloseProcess) Close() error {
	p.closes.Add(1) // Count every original call, without fake idempotence.
	p.signalOnce.Do(func() { close(p.closeCalled) })
	if p.closeGate != nil {
		<-p.closeGate
	}
	if p.autoExit {
		p.exit()
	}
	return p.closeErr
}

func (p *clientCloseProcess) exit() { p.exitOnce.Do(func() { close(p.exited) }) }

func (p *clientCloseProcess) Wait(ctx context.Context) error {
	p.waits.Add(1)
	if p.waitContext != nil {
		p.waitContext <- ctx
	}
	if p.knownExit {
		// A retained exit proof can be returned even after the caller's budget.
		// It cannot retroactively qualify timely cleanup of this owner.
		<-p.exited
		return nil
	}
	if p.waitErr != nil {
		return p.waitErr
	}
	select {
	case <-p.exited:
		return nil
	case <-ctx.Done():
		return domain.ErrUnknown
	}
}

type clientCloseBoundary struct {
	selection selectionclient.Selection
	launches  atomic.Int32
	started   chan struct{}
	cancelled chan struct{}
	released  chan struct{}
	release   sync.Once
	process   boundaryclient.Process
	launchErr error
}

func (b *clientCloseBoundary) Verify(ctx context.Context, s selectionclient.Selection) error {
	if ctx.Err() != nil || s != b.selection {
		return domain.ErrIdentity
	}
	return nil
}

func (b *clientCloseBoundary) Launch(ctx context.Context, s selectionclient.Selection) (boundaryclient.Process, error) {
	if s != b.selection {
		return nil, domain.ErrIdentity
	}
	b.launches.Add(1)
	close(b.started)
	stop := context.AfterFunc(ctx, func() { close(b.cancelled) })
	defer stop()
	<-b.released // Deliberately ignore cancellation until the test releases Launch.
	return b.process, b.launchErr
}

func (b *clientCloseBoundary) releaseLaunch() { b.release.Do(func() { close(b.released) }) }

func newClientCloseFixture(t *testing.T, process boundaryclient.Process) (*Client, *clientCloseBoundary) {
	t.Helper()
	s := testSelection()
	b := &clientCloseBoundary{
		selection: s,
		started:   make(chan struct{}),
		cancelled: make(chan struct{}),
		released:  make(chan struct{}),
		process:   process,
	}
	c, err := New(Options{
		Selection: s,
		Boundary:  b,
		Now:       func() time.Time { return s.GrantedAt.Add(time.Minute) },
		Recheck:   func(context.Context, task.Binding) error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		b.releaseLaunch()
		_ = c.Close(context.Background())
	})
	return c, b
}

func clientCloseAwait(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("controlled CPU lifetime did not reach its next boundary")
	}
}

// Models deadline expiry before delivery of the context timer notification.
// The deadline still bounds proof; Err/Done delivery is not an extension.
type delayedDeadlineContext struct {
	context.Context
	deadline time.Time
}

func (c delayedDeadlineContext) Deadline() (time.Time, bool) { return c.deadline, true }

func TestClientCleanupLateExitBeforeTimerDeliveryRemainsUnknown(t *testing.T) {
	p := newClientCloseProcess()
	p.autoExit, p.knownExit = true, true
	c, b := newClientCloseFixture(t, p)
	// Use the original lazy launch and retained proxy; no replacement process.
	b.releaseLaunch()
	if _, err := c.Observe(context.Background(), clientport.ObserveParams{
		Binding: c.selection.Binding,
		At:      completeRef(),
	}); err == nil {
		t.Fatal("controlled failed proxy disclosed a result")
	}
	c.mu.Lock()
	c.closed.Store(true)
	c.closeStarted = true
	c.closeCtx = delayedDeadlineContext{
		Context:  context.Background(),
		deadline: time.Now().Add(-time.Second),
	}
	c.closeCancel = func() {}
	c.mu.Unlock()
	c.scheduleCleanup()
	clientCloseAwait(t, c.closeDone)
	if err := c.Close(context.Background()); !errors.Is(err, domain.ErrUnknown) {
		t.Fatal("late exit used pending timer delivery to pass the original deadline", err)
	}
	if b.launches.Load() != 1 || p.closes.Load() != 1 || p.waits.Load() != 1 {
		t.Fatal("deadline check repeated original launch or cleanup")
	}
}
