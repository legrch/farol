package discover

import "context"

// A call on a file system that hangs cannot be cancelled: its goroutine is left
// to wait, what it finds is dropped, and no read of its path is begun until it
// returns.

// gate is a lock held by filling it.
type gate chan struct{}

func (g gate) lock()   { g <- struct{}{} }
func (g gate) unlock() { <-g }

// begun is one read of a path, made beside its search.
type begun struct {
	path string
	over chan struct{}
}

func (r *begun) done() bool {
	select {
	case <-r.over:
		return true
	default:
		return false
	}
}

// hangs reports a read of path that was left to run. It is called with mu held.
func (s *Service) hangs(path string) bool {
	for r := range s.left {
		if r.path == path {
			return true
		}
	}
	return false
}

// within makes one read of path beside the search and waits for it within ctx.
// It reports false where nothing was found out: the read did not end in time, or
// was not begun. What was answered after the bound is no evidence. A panic of a
// read that is waited for is its search's.
func within[T any](ctx context.Context, s *Service, path string, read func(context.Context) T) (T, bool) {
	var found, none T
	var panicked any
	s.mu.lock()
	if ctx.Err() != nil || s.hangs(path) {
		s.mu.unlock()
		return none, false
	}
	s.mu.unlock()
	r := &begun{path: path, over: make(chan struct{})}
	go func() {
		defer func() {
			panicked = recover()
			s.mu.lock()
			defer s.mu.unlock()
			delete(s.left, r)
			close(r.over)
		}()
		found = read(ctx)
	}()
	select {
	case <-r.over:
	case <-ctx.Done():
	}
	s.mu.lock()
	defer s.mu.unlock()
	if !r.done() {
		s.left[r] = true
		return none, false
	}
	if panicked != nil {
		panic(panicked)
	}
	if ctx.Err() != nil {
		return none, false
	}
	return found, true
}
