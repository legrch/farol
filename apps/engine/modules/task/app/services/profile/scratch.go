package profile

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Scratch is the directory of this run as one SelectedDirectory: it is opened
// once, for an original opening asks an empty directory and clients may be
// working in it by the next call.
func (s *Shared[L]) Scratch() store.SelectedDirectory { return scratch[L]{s} }

type scratch[L Lifetime] struct{ shared *Shared[L] }

func (d scratch[L]) Open(ctx context.Context) (store.SelectedScratch, error) {
	s := d.shared
	s.mu.lock()
	if s.ended {
		s.mu.unlock()
		return store.SelectedScratch{}, task.ErrUnavailable
	}
	scratching := s.scratching
	first := scratching == nil
	if first {
		scratching = make(chan struct{})
		s.scratching = scratching
	}
	s.mu.unlock()
	if first {
		// The directory outlives the call that happened to open it.
		root, err := s.directory.Open(context.WithoutCancel(ctx))
		s.mu.lock()
		s.scratch, s.missing = root, err
		close(scratching)
		s.mu.unlock()
	} else if !await(ctx, scratching) {
		return store.SelectedScratch{}, task.ErrUnavailable
	}
	s.mu.lock()
	defer s.mu.unlock()
	return s.scratch, s.missing
}

// Close releases the directory. Where Retire could not say that the clients all
// exited and the calls all returned, it does not, whatever the caller saw of its
// own.
func (d scratch[L]) Close(ctx context.Context, joins store.SelectedJoins) error {
	s := d.shared
	s.mu.lock()
	joins.OriginalClientExit = joins.OriginalClientExit && !s.left
	joins.ReadHandlersDrained = joins.ReadHandlersDrained && !s.undrained
	s.mu.unlock()
	return s.directory.Close(ctx, joins)
}
