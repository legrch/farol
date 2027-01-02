package handoff

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	systemclock "github.com/legrch/farol/pkg/clock"
)

type wall struct{}

func (wall) Now() time.Time { return time.Now() }

// unopened opens a lifetime without ports, over which nothing is served.
func unopened(func()) (capabilityport.HandoffParts, error) { return capabilityport.HandoffParts{}, nil }

func parts() Deps {
	return Deps{
		Rights:    task.HandoffRights{See: true},
		Open:      handoffOpener(unopened),
		Clock:     wall{},
		Deadlines: systemclock.System{},
		Agents:    idle,
		Daemon:    idle,
		Discovery: idle,
		Lifetime:  handoffRetirement(func(context.Context, func(context.Context) bool) error { return nil }),
	}
}

// closing is an owner whose end a case writes as a function.
type closing func(context.Context) error

func (f closing) Close(ctx context.Context) error { return f(ctx) }

// idle is an owner that has nothing to end.
var idle = closing(func(context.Context) error { return nil })

// serving is a run that counts the ends of its lifetime.
type serving struct {
	*Capability
	retired atomic.Int32
}

func served(rights task.HandoffRights) *serving {
	s := &serving{}
	d := parts()
	d.Rights = rights
	d.Lifetime = handoffRetirement(func(ctx context.Context, join func(context.Context) bool) error {
		s.retired.Add(1)
		join(ctx)
		return nil
	})
	s.Capability = New(d)
	return s
}

var controlling = task.HandoffRights{
	See:     true,
	Control: true,
}

// held is a call under way until the test lets it go.
func held(t *testing.T, run *Capability, effect bool) (release func()) {
	t.Helper()
	leave, err := run.Enter(effect)
	if err != nil {
		t.Fatal(err)
	}
	release = sync.OnceFunc(leave)
	t.Cleanup(release)
	return release
}

// retiring runs Retire aside and waits until it takes no more calls.
func retiring(t *testing.T, run *Capability) <-chan error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- run.Retire(context.Background()) }()
	for deadline := time.Now().Add(5 * time.Second); !run.Ending(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("never closed")
		}
	}
	return done
}

func pending(t *testing.T, what string, done <-chan error) {
	t.Helper()
	select {
	case err := <-done:
		t.Fatal(what, err)
	case <-time.After(20 * time.Millisecond):
	}
}

type handoffOpener func(func()) (capabilityport.HandoffParts, error)

func (f handoffOpener) Open(launched func()) (capabilityport.HandoffParts, error) {
	return f(launched)
}

type handoffRetirement func(context.Context, func(context.Context) bool) error

func (f handoffRetirement) Retire(ctx context.Context, join func(context.Context) bool) error {
	return f(ctx, join)
}
