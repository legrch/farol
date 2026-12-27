package route

import (
	"context"
	"sync"
	"time"
)

type borrowScope struct {
	mu     sync.Mutex
	active bool
	owner  *owner
	ctx    context.Context
	until  time.Time
}

// borrowContext observes cancellation of the original synchronous borrow even
// when its caller supplies a fresh context to Reverify. The fixed borrow bound
// is independently enforced through Deadline by every native check.
type borrowContext struct {
	context.Context
	original context.Context
}

func (c borrowContext) Err() error {
	if err := c.original.Err(); err != nil {
		return err
	}
	return c.Context.Err()
}

// Reverify synchronously rechecks the active borrow's pinned routes without
// reacquiring Routes' gate. An effect fence may call this inside WithFiles.
// It grants no authority. Callers must not invoke it concurrently or from
// asynchronous work. After callback return it refuses before any I/O.
func (f Files) Reverify(ctx context.Context) error {
	return f.scope.reverify(ctx)
}

func (s *borrowScope) reverify(ctx context.Context) error {
	if ctx == nil || s == nil {
		return dependencyFailure(ctx)
	}
	if !s.mu.TryLock() {
		return combine(failure(CodeBorrow, false, nil), contextFailure(ctx))
	}
	defer s.mu.Unlock()
	if !s.active {
		return combine(failure(CodeBorrow, false, nil), contextFailure(ctx))
	}
	ctx, cancel := context.WithDeadline(ctx, s.until)
	defer cancel()
	effective := borrowContext{Context: ctx, original: s.ctx}
	if err := contextFailure(effective); err != nil {
		return err
	}
	return combine(s.owner.verify(effective), contextFailure(effective))
}

func (s *borrowScope) end() {
	// Keep the outer gate and original file references until an actual scoped
	// native return, even if a caller violates the synchronous-only contract.
	s.mu.Lock()
	defer s.mu.Unlock()
	s.active = false
}
