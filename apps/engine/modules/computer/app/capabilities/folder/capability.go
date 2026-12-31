// Package folder owns what was picked, added and measured of the owner's
// folders: the pick and the add of a folder, its check and verification, its
// withdrawal when it is gone and the bounded reads of it. The desktop keeps the
// native pickers and dialogs and the display, and passes what only it knows as
// Facts.
//
// A command reads folders within one bound and then answers without what it did
// not get: a read of a volume that hangs cannot be cancelled. The bound covers no
// write.
//
// mu guards the pick, the addition, the folders being measured and the reads left
// to run. It is held over no write, no inspection, no read and no measurement,
// and this package calls no service.
package folder

import (
	"context"
	"errors"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// Dependencies are the owners around the folders.
type Dependencies struct {
	Records   capability.FolderRecords
	Roots     repo.FolderRoots
	Browser   capability.FolderBrowser
	Connector capability.FolderConnector
	// Slot is the connector's one operation, which a verification takes for as
	// long as it lasts; without one nothing is claimed.
	Slot capability.CheckSlot
	// Authority is held for as long as a withdrawal lasts. Every other change of
	// what is approved is asked for by its owner, which then holds it.
	Authority capability.ChangeReservation
	// Facts is what this process knows of the desktop, as a launch asks it.
	Facts func() rules.Facts
	// BuildID is the build this process is.
	BuildID string
	// Home is the owner's home, whose credential stores are never approved.
	Home string
	// Now keeps its monotonic reading: a pick ends by either clock.
	Now func() time.Time
	// NewID names a pick or a folder, in the form the settings file and the window
	// require of one: a version 4 UUID.
	NewID func() string
	// WithTimeout is the context function of that name, injected because this
	// layer may not reach it. It bounds a record write and the reads of folders.
	WithTimeout func(context.Context, time.Duration) (context.Context, context.CancelFunc)
}

// kept is the context of a record write, which is finished whatever becomes of
// the caller: ended between the save of the document and its serving, it would
// leave the two apart. The write has its own time limit instead.
func (s *Capability) kept(ctx context.Context) (context.Context, context.CancelFunc) {
	return s.deps.WithTimeout(context.WithoutCancel(ctx), rules.RecordLimit)
}

// gate is a lock held by filling it.
type gate chan struct{}

func (g gate) lock() {
	g <- struct{}{}
}

func (g gate) unlock() {
	<-g
}

// Capability is the one owner of what was picked, added and measured.
type Capability struct {
	deps            Dependencies
	mu              gate
	picked          *pick
	addedID         string
	addedGeneration uint64
	// measuring are the launch check's measurements under way, by root.
	measuring map[string]*measurement
	// left are the reads a command stopped waiting for that still run.
	left map[*reading]bool
}

// New composes the owner. Nothing is read or written.
func New(deps Dependencies) *Capability {
	return &Capability{deps: deps, mu: make(gate, 1), measuring: map[string]*measurement{}, left: map[*reading]bool{}}
}

// pick is the one pending pick.
type pick struct {
	id     string
	picked rules.Picked
	until  time.Time
}

// state is what the saved document says, false where it cannot be shown.
func (s *Capability) state(ctx context.Context) (settings.State, bool) {
	return settings.Shown(s.deps.Records.Current(ctx))
}

// running reports a connector that holds the approval.
func (s *Capability) running(facts rules.Facts) bool {
	return facts.Connecting || s.deps.Connector.Running()
}

// identity measures the directory at root within the bound.
func (s *Capability) identity(ctx, bound context.Context, root string) (authority.RootIdentity, error) {
	return within(ctx, bound, s, root, func(context.Context) (authority.RootIdentity, error) { return s.deps.Roots.Identity(root) })
}

// A read of a folder that found nothing out: it did not end within the bound, or
// it was not begun.
var (
	errLate    = errors.New("folder read did not end within its bound")
	errNotRead = errors.New("folder read was not begun")
)

// unread reports a failure that judges nothing about the folder: not measured is
// not gone.
func unread(err error) bool {
	return errors.Is(err, errLate) || errors.Is(err, errNotRead)
}

// reading is one read at a saved root, made beside its command. A call on a
// volume that hangs cannot be cancelled: its goroutine is left to wait, and what
// it finds after its command answered is dropped.
type reading struct {
	root string
	over chan struct{}
}

// begin makes one read beside the caller. It is called with mu held, and so is
// settle, where there is one, as the read ends.
func (s *Capability) begin(root string, read, settle func()) *reading {
	r := &reading{root: root, over: make(chan struct{})}
	go func() {
		read()
		s.mu.lock()
		defer s.mu.unlock()
		if settle != nil {
			settle()
		}
		delete(s.left, r)
		close(r.over)
	}()
	return r
}

// ended waits for the read and reports whether it ended within ctx.
func (r *reading) ended(ctx context.Context) bool {
	select {
	case <-r.over:
	case <-ctx.Done():
	}
	return r.done()
}

func (r *reading) done() bool {
	select {
	case <-r.over:
		return true
	default:
		return false
	}
}

// awaited waits for the read within the bound of its command. One that did not
// end is left to run, and its root hangs until it returns.
func (s *Capability) awaited(bound context.Context, r *reading) bool {
	if r.ended(bound) {
		return true
	}
	s.mu.lock()
	defer s.mu.unlock()
	if r.done() {
		return true
	}
	s.left[r] = true
	return false
}

// hangs reports a read of root that was left to run. It is called with mu held.
func (s *Capability) hangs(root string) bool {
	for r := range s.left {
		if r.root == root {
			return true
		}
	}
	return false
}

// readBound is the bound of the folder reads of one command of the owner. It is not the
// caller's: a caller that has gone changes nothing of what is found.
func (s *Capability) readBound(ctx context.Context) (context.Context, context.CancelFunc) {
	return s.deps.WithTimeout(context.WithoutCancel(ctx), rules.ReadLimit)
}

// within makes one read of a saved root within the bound of its command. No read
// of a root is begun while an earlier one of it hangs, nor once the bound is
// spent. The read is told the caller's request, and to end once it is given up,
// so that it renews and discloses nothing afterwards. A panic of a read that is
// waited for is its command's, as if the command had made the call itself.
func within[T any](ctx, bound context.Context, s *Capability, root string, read func(context.Context) (T, error)) (T, error) {
	var found, none T
	var failed error
	var panicked any
	told, end := context.WithCancel(ctx)
	defer end()
	s.mu.lock()
	if bound.Err() != nil || s.hangs(root) {
		s.mu.unlock()
		return none, errNotRead
	}
	started := s.begin(root, func() {
		defer func() { panicked = recover() }()
		found, failed = read(told)
	}, nil)
	s.mu.unlock()
	if !s.awaited(bound, started) {
		return none, errLate
	}
	if panicked != nil {
		panic(panicked)
	}
	return found, failed
}
