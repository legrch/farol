package handoff

import (
	"context"
	"sync"

	"github.com/legrch/farol/modules/task/app/ports/store"
	"github.com/legrch/farol/modules/task/domain/task"
)

// Lifetime is what the shared owner ends.
type Lifetime interface {
	comparable
	Close(context.Context) error
}

// Shared is the one Task lifetime of an engine run and the scratch it works in.
// The selected read and the handoff open each on first use and answer the same
// one to both, so the journal is opened once. The run ends it once, after the
// last handoff call.
type Shared[L Lifetime] struct {
	directory store.SelectedDirectory
	open      func() (L, error)

	mu       sync.Mutex
	lifetime L
	err      error
	opened   bool
	ended    bool
	// left is set when a lifetime did not end cleanly: a client of it may run on.
	left bool

	scratched bool
	scratch   store.SelectedScratch
	missing   error
}

// NewShared opens nothing.
func NewShared[L Lifetime](directory store.SelectedDirectory, open func() (L, error)) *Shared[L] {
	return &Shared[L]{directory: directory, open: open}
}

// Open answers the lifetime, opening it on the first call. A failed opening is
// not tried again, and nothing opens after Retire. A lifetime answered beside an
// error is still retired.
func (s *Shared[L]) Open() (L, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ended {
		var none L
		return none, task.ErrUnavailable
	}
	if !s.opened {
		s.opened = true
		s.lifetime, s.err = s.open()
	}
	return s.lifetime, s.err
}

// Retire ends the lifetime that was opened, if one was.
func (s *Shared[L]) Retire(ctx context.Context) error {
	s.mu.Lock()
	s.ended = true
	lifetime := s.lifetime
	s.mu.Unlock()
	var none L
	if lifetime == none {
		return nil
	}
	err := lifetime.Close(ctx)
	if err != nil {
		s.mu.Lock()
		s.left = true
		s.mu.Unlock()
	}
	return err
}

// Scratch is the directory of this run as one SelectedDirectory: it is opened
// once, for an original opening asks an empty directory and clients may be
// working in it by the next call.
func (s *Shared[L]) Scratch() store.SelectedDirectory { return scratch[L]{s} }

type scratch[L Lifetime] struct{ shared *Shared[L] }

func (d scratch[L]) Open(ctx context.Context) (store.SelectedScratch, error) {
	s := d.shared
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ended {
		return store.SelectedScratch{}, task.ErrUnavailable
	}
	if !s.scratched {
		s.scratched = true
		// The directory outlives the call that happened to open it.
		s.scratch, s.missing = s.directory.Open(context.WithoutCancel(ctx))
	}
	return s.scratch, s.missing
}

// Close releases the directory. The clients did not all exit where Retire said
// so, whatever the caller saw of its own.
func (d scratch[L]) Close(ctx context.Context, joins store.SelectedJoins) error {
	s := d.shared
	s.mu.Lock()
	joins.OriginalClientExit = joins.OriginalClientExit && !s.left
	s.mu.Unlock()
	return s.directory.Close(ctx, joins)
}
