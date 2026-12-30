// Package selection owns the lifecycle of the one explicitly selected provider
// read: one lazy opening, a sticky failure, a handler drain and one bounded
// cleanup whose unproved outcome stays unknown.
package selection

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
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

// Fence holds one selected read to the publication and reader it was sealed to.
type Fence struct {
	published peer.SelectedPublication
	reader    client.SelectedReader
	owner     peer.SelectedOwner
}

// Seal captures the current publication for the named host slot. Only the Codex
// slot has a selected read.
func Seal(ctx context.Context, hostID string, reader client.SelectedReader, owner peer.SelectedOwner) (*Fence, error) {
	if reader == nil || hostID != "codex" {
		return nil, task.ErrUnavailable
	}
	published, err := owner(ctx)
	if err != nil {
		return nil, err
	}
	published.Binding.HostID = hostID
	return &Fence{published: published, reader: reader, owner: owner}, nil
}

// Published is the sealed publication, with the host slot it was sealed for.
func (f *Fence) Published() peer.SelectedPublication { return f.published }

// HostRead is the trusted launcher's optional selected read of one host. It
// reuses one original Task reader and owns no client, admission, journal or
// native qualification. Normal startup leaves none.
type HostRead struct {
	HostID string
	Reader client.SelectedReader
}

// SlotLease admits one read of a slot: the deadline of its lease and a check that
// the lease still holds.
type SlotLease = func(context.Context) (time.Time, func(context.Context) error, error)

// SlotDependencies are what one slot is read over. WithDeadline is the context
// function of that name.
type SlotDependencies struct {
	Owner        peer.SelectedOwner
	Lease        SlotLease
	WithDeadline func(context.Context, time.Time) (context.Context, context.CancelFunc)
}

// Slot is the selected read of one connector slot, sealed to the publication it
// was taken from.
type Slot struct {
	fence *Fence
	d     SlotDependencies
}

// Open seals this read to what its owner publishes now. An absent or unsealable
// read opens none.
func (h *HostRead) Open(ctx context.Context, d SlotDependencies) *Slot {
	if h == nil {
		return nil
	}
	fence, err := Seal(ctx, h.HostID, h.Reader, d.Owner)
	if err != nil {
		return nil
	}
	return &Slot{fence: fence, d: d}
}

// Published is what the slot is sealed to.
func (s *Slot) Published() peer.SelectedPublication { return s.fence.Published() }
