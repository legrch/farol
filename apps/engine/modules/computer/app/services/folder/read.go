package folder

import (
	"context"
	"errors"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// How long one command waits for the folders it reads, and the launch check for
// all of them: under the desktop's wait for the answer of a command that writes,
// with time left for the write.
const readLimit = 20 * time.Second

// A read of a folder that found nothing out: it did not end within the bound, or
// it was not begun.
var (
	errLate    = errors.New("folder read did not end within its bound")
	errNotRead = errors.New("folder read was not begun")
)

// unread reports a failure that judges nothing about the folder: not measured is
// not gone.
func unread(err error) bool { return errors.Is(err, errLate) || errors.Is(err, errNotRead) }

// reading is one read at a saved root, made beside its command. A call on a
// volume that hangs cannot be cancelled: its goroutine is left to wait, and what
// it finds after its command answered is dropped.
type reading struct {
	root string
	over chan struct{}
}

// begin makes one read beside the caller. It is called with mu held, and so is
// settle, where there is one, as the read ends.
func (s *Service) begin(root string, read, settle func()) *reading {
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
func (s *Service) awaited(bound context.Context, r *reading) bool {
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
func (s *Service) hangs(root string) bool {
	for r := range s.left {
		if r.root == root {
			return true
		}
	}
	return false
}

// readBound is the bound of the folder reads of one command of the owner. It is not the
// caller's: a caller that has gone changes nothing of what is found.
func (s *Service) readBound(ctx context.Context) (context.Context, context.CancelFunc) {
	return s.deps.WithTimeout(context.WithoutCancel(ctx), readLimit)
}

// within makes one read of a saved root within the bound of its command. No read
// of a root is begun while an earlier one of it hangs, nor once the bound is
// spent. The read is told the caller's request, and to end once it is given up,
// so that it renews and discloses nothing afterwards. A panic of a read that is
// waited for is its command's, as if the command had made the call itself.
func within[T any](ctx, bound context.Context, s *Service, root string, read func(context.Context) (T, error)) (T, error) {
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

// IdentifyQuery asks which directory stands at a saved root.
type IdentifyQuery struct{ Root string }

// IdentifyResult is its answer. Unread: the root was not measured within the
// bound, so nothing was found out about it and there is no identity.
type IdentifyResult struct {
	Identity authority.RootIdentity
	Unread   bool
}

// Identify is the automatic resume's measurement of a saved root: bounded, and
// one account of what hangs with the commands. An error is the measurement's own
// failure. Unlike a command it ends with its caller, so that a Quit does not wait
// for it: the measurement decides nothing by itself.
func (s *Service) Identify(ctx context.Context, query IdentifyQuery) (*IdentifyResult, error) {
	waiting, stop := s.deps.WithTimeout(ctx, readLimit)
	defer stop()
	identity, err := s.identity(ctx, waiting, query.Root)
	switch {
	case unread(err):
		return &IdentifyResult{Unread: true}, nil
	case err != nil:
		return nil, err
	}
	return &IdentifyResult{Identity: identity}, nil
}

// identity measures the directory at root within the bound.
func (s *Service) identity(ctx, bound context.Context, root string) (authority.RootIdentity, error) {
	return within(ctx, bound, s, root, func(context.Context) (authority.RootIdentity, error) { return s.deps.Roots.Identity(root) })
}
