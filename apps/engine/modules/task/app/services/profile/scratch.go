package profile

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Scratch is the directory the clients of this lifetime work in: it is opened
// once, for an original opening asks an empty directory and clients may be
// working in it by the next call. Retire releases it.
func (s *Shared[L]) Scratch(ctx context.Context) (store.Scratch, error) {
	s.mu.lock()
	if s.ended {
		s.mu.unlock()
		return store.Scratch{}, task.ErrUnavailable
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
		return store.Scratch{}, task.ErrUnavailable
	}
	s.mu.lock()
	defer s.mu.unlock()
	return s.scratch, s.missing
}
