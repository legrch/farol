// Package selection owns the lifecycle of the one explicitly selected provider
// read: one lazy opening, a sticky failure, a handler drain and one bounded
// cleanup whose unproved outcome stays unknown.
package selection

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/store"
)

const cleanupBudget = 2 * time.Second

// Gate serializes one selected read. Production supplies a mutex.
type Gate interface {
	Lock()
	Unlock()
}

// Dependencies are a Service's ports. AfterFunc and WithTimeout are the context
// functions of those names, injected because this layer may not reach them.
type Dependencies struct {
	Scratch     store.SelectedDirectory
	Profiles    capability.SelectedProfiles
	Gate        Gate
	AfterFunc   func(context.Context, func()) (stop func() bool)
	WithTimeout func(context.Context, time.Duration) (context.Context, context.CancelFunc)
	Now         func() time.Time
}

// Service retains the original opening attempt, source, scratch and reader; no
// failure replaces any of them.
type Service struct {
	gate         Gate
	after        func(context.Context, func()) func() bool
	timeout      func(context.Context, time.Duration) (context.Context, context.CancelFunc)
	now          func() time.Time
	lifetime     context.Context
	cancel       context.CancelFunc
	scratch      store.SelectedDirectory
	profiles     capability.SelectedProfiles
	source       capability.SelectedSource
	reader       client.SelectedReader
	initDone     chan struct{}
	initErr      error
	unattempted  bool
	handlers     int
	drained      chan struct{}
	shut         bool
	closing      bool
	closeDone    chan struct{}
	closeContext context.Context
	closeErr     error
}

// New is inert. Ending ctx cancels every read; only Close releases resources.
func New(ctx context.Context, d Dependencies) *Service {
	lifetime, cancel := context.WithCancel(ctx)
	return &Service{gate: d.Gate, after: d.AfterFunc, timeout: d.WithTimeout, now: d.Now, lifetime: lifetime, cancel: cancel, scratch: d.Scratch, profiles: d.Profiles, drained: make(chan struct{})}
}

// Current is the selected read of a runtime that is still open. An absent or
// withdrawn runtime has none, and a nil Service refuses every read.
func Current[H any](runtime *H, state func(*H) (closed bool, read *Service)) *Service {
	if runtime == nil {
		return nil
	}
	closed, read := state(runtime)
	if closed {
		return nil
	}
	return read
}
