package profile

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// lateBudget is what the end of a lifetime gets that arrived after Retire, and
// releaseBudget what the release of the scratch gets, whatever Retire was asked
// under.
const (
	lateBudget    = 9 * time.Second
	releaseBudget = 2 * time.Second
)

// gate is a lock held by filling it.
type gate chan struct{}

func (g gate) lock()   { g <- struct{}{} }
func (g gate) unlock() { <-g }

// closer is the lifetime the shared owner ends.
type closer interface {
	comparable
	Close(context.Context) error
}

// Shared is the one Task lifetime of an engine run and the scratch it works in.
// The handoff opens each on first use and every later call is answered the same
// one, so the journal is opened once. The run ends it once, after the last
// handoff call.
type Shared[L closer] struct {
	directory store.ScratchDirectory
	open      func() (L, error)
	timeout   func(context.Context, time.Duration) (context.Context, context.CancelFunc)

	// mu guards the rest.
	mu gate
	// opening is closed once lifetime and err hold the answer of the one
	// opening. Nothing is opened under mu: a filesystem that stalls must not
	// hold the end of the run.
	opening  chan struct{}
	lifetime L
	err      error
	ended    bool
	// abandoned says that Retire stopped waiting for the opening, so whoever
	// opens ends what arrives.
	abandoned bool
	// left is set when a lifetime did not end cleanly: a client of it may run on.
	// undrained is set when a call did not return: it may still use the scratch.
	left, undrained bool

	// scratching is closed once scratch and missing are answered. The release
	// takes it, and unreleased keeps what that release came to.
	scratching chan struct{}
	scratch    store.Scratch
	missing    error
	unreleased error
}

// NewShared opens nothing. timeout is context.WithTimeout, injected because this
// layer may not reach it.
func NewShared[L closer](directory store.ScratchDirectory, open func() (L, error), timeout func(context.Context, time.Duration) (context.Context, context.CancelFunc)) *Shared[L] {
	return &Shared[L]{directory: directory, open: open, timeout: timeout, mu: make(gate, 1)}
}

// Open answers the lifetime, opening it on the first call. A failed opening is
// not tried again, and nothing opens after Retire. A lifetime answered beside an
// error is still retired.
func (s *Shared[L]) Open() (L, error) {
	s.mu.lock()
	opening, ended := s.opening, s.ended
	first := opening == nil && !ended
	if first {
		opening = make(chan struct{})
		s.opening = opening
	}
	s.mu.unlock()
	switch {
	case first:
		s.original(opening)
	case !ended:
		<-opening
	}
	s.mu.lock()
	defer s.mu.unlock()
	if s.ended {
		var none L
		return none, task.ErrUnavailable
	}
	return s.lifetime, s.err
}

// original is the one opening. One that Retire no longer waits for ends what it
// got: nobody else can.
func (s *Shared[L]) original(opening chan struct{}) {
	lifetime, err := s.open()
	s.mu.lock()
	s.lifetime, s.err = lifetime, err
	close(opening)
	abandoned := s.abandoned
	s.mu.unlock()
	var none L
	if abandoned && lifetime != none {
		ctx, cancel := s.timeout(context.Background(), lateBudget)
		defer cancel()
		_ = lifetime.Close(ctx) // Retire already told that it may run on.
	}
}

// Retire ends the lifetime that was opened, if one was, then asks join whether
// every call that used it has returned, and last releases the scratch that was
// opened. An opening that was not plainly refused, and an opening, an end or a
// join that outlasts ctx, leave the outcome unknown, and the scratch in place.
func (s *Shared[L]) Retire(ctx context.Context, join func(context.Context) bool) error {
	err := s.end(ctx)
	if !join(ctx) {
		s.mu.lock()
		s.undrained = true
		s.mu.unlock()
		err = errors.Join(task.ErrUnknown, err)
	}
	if released := s.release(); released != nil {
		err = errors.Join(err, released)
	}
	return err
}

// release closes the scratch that was opened, once, with what is known of its
// users: where a client may run on or a call did not return, the directory stays
// as it is. Nothing opens after the end, so an opening under way is the last
// one, and it is closed also when it outlasts the budget. Every later release
// tells what the first did.
func (s *Shared[L]) release() error {
	s.mu.lock()
	scratching, told := s.scratching, s.unreleased
	s.scratching = nil
	s.mu.unlock()
	if scratching == nil {
		return told
	}
	ctx, cancel := s.timeout(context.Background(), releaseBudget)
	defer cancel()
	result := make(chan error, 1)
	done := make(chan struct{})
	go func() {
		<-scratching
		s.mu.lock()
		joins := store.ScratchJoins{ClientsExited: !s.left, CallsReturned: !s.undrained}
		s.mu.unlock()
		result <- s.directory.Close(ctx, joins)
		close(done)
	}()
	err := task.ErrUnknown
	if await(ctx, done) {
		err = <-result
	}
	s.mu.lock()
	s.unreleased = err
	s.mu.unlock()
	return err
}

// end takes no further opening and ends what the one opening made.
func (s *Shared[L]) end(ctx context.Context) error {
	s.mu.lock()
	s.ended = true
	opening := s.opening
	s.mu.unlock()
	if opening == nil {
		return nil
	}
	if !await(ctx, opening) {
		s.mu.lock()
		// The opener stores and closes under mu, so exactly one of both ends
		// what it got.
		if !closed(opening) {
			s.abandoned, s.left = true, true
			s.mu.unlock()
			return task.ErrUnknown
		}
		s.mu.unlock()
	}
	s.mu.lock()
	lifetime, failed := s.lifetime, s.err
	s.mu.unlock()
	var lost error
	if task.Unproved(failed) {
		lost = fmt.Errorf("%w: opening: %w", task.ErrUnknown, failed)
		s.mu.lock()
		s.left = true // What it left open was never closed.
		s.mu.unlock()
	}
	var none L
	if lifetime == none {
		return lost
	}
	// The end closes a journal, which takes no context.
	result := make(chan error, 1)
	done := make(chan struct{})
	go func() {
		result <- lifetime.Close(ctx)
		close(done)
	}()
	err := task.ErrUnknown
	if await(ctx, done) {
		err = <-result
	}
	if err != nil {
		s.mu.lock()
		s.left = true
		s.mu.unlock()
	}
	if lost != nil {
		return errors.Join(lost, err)
	}
	return err
}

// await is true once done is closed. One already closed wins over an ended ctx.
func await(ctx context.Context, done <-chan struct{}) bool {
	if closed(done) {
		return true
	}
	select {
	case <-done:
		return true
	case <-ctx.Done():
		return closed(done)
	}
}

func closed(done <-chan struct{}) bool {
	select {
	case <-done:
		return true
	default:
		return false
	}
}
