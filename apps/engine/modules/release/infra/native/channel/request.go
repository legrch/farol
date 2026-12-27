package channel

import (
	"context"
	"errors"
	"os"
	"sync"
	"time"
)

const maxRequest = 8192

// Request owns a single inherited request byte stream. Copies share the same
// private one-shot state. It grants no launch, peer, JSON or application authority.
type Request struct {
	state *requestState
}

type requestState struct {
	mu        sync.Mutex
	input     *owned
	used      bool
	closed    bool
	stop      chan struct{}
	active    sync.WaitGroup
	closeOnce sync.Once
	closeErr  error
	terminal  error
	// Deterministic native-boundary tests only; nil in production.
	beforeIO func()
	afterIO  func(string)
}

func requestFailure(code string, uncertain bool, causes ...error) error {
	return failure("request_"+code, uncertain, causes...)
}

// TakeRequest transfers exclusive ownership of file ON CALL, including failure.
// The caller must supply a unique open-file description, without dup aliases or
// other os.File wrappers, and never use it again. It must not be shared with a
// lease, ACK or continuation channel. Native metadata cannot prove uniqueness
// or peer trust. No descriptor-number discovery or role binding is performed.
//
// Only read-end pipes and stream sockets are accepted. Owned O_NONBLOCK is
// enabled and socket SO_LINGER disabled so native reads and cleanup are bounded.
// FD_CLOEXEC is added so no exec'd child inherits the request; failure refuses
// before any read.
func TakeRequest(file *os.File) (*Request, error) {
	if file == nil {
		return nil, requestFailure("required", false)
	}
	o := &owned{file: file}
	if err := configure(o, false); err != nil {
		prepareErr := prepareClose(file)
		closeErr := o.close()
		f := requestFailure("channel", closeErr != nil, err, prepareErr, closeErr).(*Failure)
		f.CleanupUnconfirmed = closeErr != nil
		return nil, f
	}
	return &Request{state: &requestState{input: o, stop: make(chan struct{})}}, nil
}

func (r *requestState) begin() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return requestFailure("closed", false, r.terminal)
	}
	if r.used {
		return requestFailure("used", false, r.terminal)
	}
	r.used = true
	r.active.Add(1)
	return nil
}

func (r *requestState) guard(ctx context.Context, until time.Time) string {
	if ctx == nil || until.IsZero() {
		return "bounds"
	}
	select {
	case <-r.stop:
		return "closed"
	default:
	}
	ctxErr := ctx.Err()
	if errors.Is(ctxErr, context.DeadlineExceeded) {
		return "deadline"
	}
	if ctxErr != nil {
		return "cancelled"
	}
	now := time.Now()
	if !now.Before(until) {
		return "deadline"
	}
	// Check the actual earlier boundary even if its timer has not run yet.
	if deadline, ok := ctx.Deadline(); ok && !now.Before(deadline) {
		return "deadline"
	}
	return ""
}

func (r *requestState) pause(ctx context.Context, until time.Time) {
	delay := min(pollInterval, time.Until(until))
	if deadline, ok := ctx.Deadline(); ok {
		delay = min(delay, time.Until(deadline))
	}
	timer := time.NewTimer(max(delay, 0))
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-r.stop:
	case <-timer.C:
	}
}

// Read consumes the one attempt, including invalid or cancelled calls, and
// returns only 1..8192 opaque bytes sealed by EOF within originalUntil and any
// earlier context boundary. The attempt always closes its retained owner, and
// every failure returns nil bytes. No failure permits rearming with fresh bounds.
func (r *Request) Read(ctx context.Context, originalUntil time.Time) ([]byte, error) {
	if r == nil || r.state == nil {
		return nil, requestFailure("closed", false)
	}
	return r.state.read(ctx, originalUntil)
}

func (r *requestState) read(ctx context.Context, until time.Time) (data []byte, err error) {
	if err = r.begin(); err != nil {
		return nil, err
	}
	defer r.active.Done()
	defer func() {
		err = retainBounds(err, requestGuardCode(r.guard(ctx, until)), false, ctx, until)
		// Cleanup is mandatory even after the original bounds expire.
		if closeErr := r.input.close(); closeErr != nil {
			err = cleanupFailure("request_close", false, err, closeErr)
		}
		if r.afterIO != nil {
			r.afterIO("close")
		}
		err = retainBounds(err, requestGuardCode(r.guard(ctx, until)), false, ctx, until)
		if err != nil {
			data = nil
		}
		r.mu.Lock()
		r.terminal = err
		r.mu.Unlock()
	}()
	var buffer [maxRequest + 1]byte
	size := 0
	var lastErr error
	for {
		if code := r.guard(ctx, until); code != "" {
			return nil, requestFailure(code, false, lastErr, boundCauses(ctx, until))
		}
		var n int
		var nativeErr error
		attempted := false
		// Control retains the exact owned descriptor through the actual
		// nonblocking syscall. There is no detached syscall goroutine.
		controlErr := r.input.raw.Control(func(fd uintptr) {
			if r.beforeIO != nil {
				r.beforeIO()
			}
			if r.guard(ctx, until) == "" {
				attempted = true
				n, nativeErr = r.input.readBytes(int(fd), buffer[size:])
			}
		})
		lastErr = errors.Join(controlErr, nativeErr)
		if attempted && r.afterIO != nil {
			if n == 0 && nativeErr == nil && controlErr == nil {
				r.afterIO("eof")
			} else {
				r.afterIO("read")
			}
		}
		if code := r.guard(ctx, until); code != "" {
			return nil, ioFailure("request_"+code, false, controlErr, nativeErr, boundCauses(ctx, until))
		}
		if controlErr != nil || (nativeErr != nil && !retryable(nativeErr)) {
			return nil, ioFailure("request_read", false, controlErr, nativeErr)
		}
		if n > 0 {
			size += n
			if size > maxRequest {
				return nil, requestFailure("size", false)
			}
		} else if nativeErr == nil {
			if size == 0 {
				return nil, requestFailure("empty", false)
			}
			return append([]byte(nil), buffer[:size]...), nil
		}
		r.pause(ctx, until)
	}
}

// Close cancels and joins the actual active read before returning, then closes
// the retained owner exactly once. Copies share idempotent cleanup and cannot
// reuse the request. Nil and zero wrappers fail closed.
func (r *Request) Close() error {
	if r == nil || r.state == nil {
		return requestFailure("closed", false)
	}
	s := r.state
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.closed = true
		close(s.stop)
		s.mu.Unlock()
		s.active.Wait()
		if closeErr := s.input.close(); closeErr != nil {
			s.closeErr = s.terminal
			if s.closeErr == nil {
				s.closeErr = cleanupFailure("request_close", false, nil, closeErr)
			}
		} else {
			s.closeErr = retainedFailure(s.terminal)
		}
	})
	return s.closeErr
}

func requestGuardCode(code string) string {
	if code == "" {
		return ""
	}
	return "request_" + code
}

// Parent owns the three pipes of one helper exchange. Copies share state. Start
// borrows the child ends only until it returns; it must arrange any inheritance
// before returning. This transport does not launch or authenticate a peer.
type Parent struct {
	state *parentState
}

type parentState struct {
	mu                                            sync.Mutex
	active                                        sync.WaitGroup
	closed, busy, exchanged, succeeded, continued bool
	until                                         time.Time
	cancel                                        context.CancelFunc
	request, frames                               *Channels
	childRequest, childAck, childContinue         *os.File
	closeOnce                                     sync.Once
	closeErr                                      error
}

// NewParent constructs unique request, ACK and continuation pipes.
func NewParent() (*Parent, error) {
	var files []*os.File
	pipe := func() (*os.File, *os.File, error) {
		r, w, err := os.Pipe()
		if err == nil {
			files = append(files, r, w)
		}
		return r, w, err
	}
	fail := func(err error) (*Parent, error) {
		for _, f := range files {
			err = errors.Join(err, f.Close())
		}
		return nil, err
	}
	rReq, wReq, err := pipe()
	if err != nil {
		return fail(err)
	}
	rAck, wAck, err := pipe()
	if err != nil {
		return fail(err)
	}
	rCont, wCont, err := pipe()
	if err != nil {
		return fail(err)
	}
	// Take consumes its arguments even on failure; exclude them from cleanup
	// before transferring ownership.
	files = []*os.File{rReq, wAck, rCont, rAck, wCont}
	req, err := Take(wReq, nil)
	if err != nil {
		return fail(err)
	}
	files = []*os.File{rReq, wAck, rCont}
	frames, err := Take(wCont, rAck)
	if err != nil {
		return fail(errors.Join(err, req.Close()))
	}
	return &Parent{state: &parentState{request: req, frames: frames, childRequest: rReq, childAck: wAck, childContinue: rCont}}, nil
}

func (s *parentState) begin(ctx context.Context, exchange bool) (context.Context, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.busy || (exchange && s.exchanged) || (!exchange && (!s.succeeded || s.continued)) {
		return nil, failure("parent_state", false)
	}
	if exchange {
		s.exchanged = true
	} else {
		s.continued = true
	}
	if ctx == nil {
		return nil, failure("bounds", false)
	}
	deadline, ok := ctx.Deadline()
	if !ok {
		return nil, failure("bounds", false)
	}
	if exchange {
		s.until = deadline
	} else if s.until.Before(deadline) {
		deadline = s.until
	}
	bounded, cancel := context.WithDeadline(ctx, deadline)
	s.cancel = cancel
	s.busy = true
	s.active.Add(1)
	return bounded, nil
}

func (s *parentState) end() {
	s.mu.Lock()
	s.cancel()
	s.cancel = nil
	s.busy = false
	s.mu.Unlock()
	s.active.Done()
}

func (s *parentState) closeChildren() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var err error
	for _, f := range []*os.File{s.childRequest, s.childAck, s.childContinue} {
		if f != nil {
			err = errors.Join(err, f.Close())
		}
	}
	s.childRequest, s.childAck, s.childContinue = nil, nil, nil
	return err
}

// Exchange makes exactly one bounded request and reads a bounded ACK to EOF.
// Admit runs after start and child-end cleanup, immediately before request I/O.
func (p *Parent) Exchange(ctx context.Context, request []byte, start func(request, ack, continuation *os.File) error, admit func() error) ([]byte, error) {
	if p == nil || p.state == nil {
		return nil, failure("parent_closed", false)
	}
	s := p.state
	ctx, err := s.begin(ctx, true)
	if err != nil {
		return nil, err
	}
	defer s.end()
	if len(request) < 1 || len(request) > maxRequest || start == nil || admit == nil {
		return nil, errors.Join(failure("parent_arguments", false), s.closeChildren())
	}
	request = append([]byte(nil), request...)
	if err = parentBounds(ctx, s.until); err != nil {
		return nil, errors.Join(err, s.closeChildren())
	}
	err = start(s.childRequest, s.childAck, s.childContinue)
	err = errors.Join(err, s.closeChildren())
	if err != nil {
		return nil, err
	}
	if err = parentBounds(ctx, s.until); err != nil {
		return nil, err
	}
	if err = admit(); err != nil {
		return nil, err
	}
	if err = s.request.state.emit(ctx, s.until, request, maxRequest); err != nil {
		return nil, err
	}
	ack, err := s.frames.AwaitContinue(ctx, s.until)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	if s.closed || parentBounds(ctx, s.until) != nil {
		s.mu.Unlock()
		return nil, failure("parent_bounds", false, ctx.Err())
	}
	s.succeeded = true
	s.mu.Unlock()
	return ack, nil
}

func parentBounds(ctx context.Context, until time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !time.Now().Before(until) {
		return context.DeadlineExceeded
	}
	return nil
}

// Continue sends one bounded frame under the original or earlier deadline.
func (p *Parent) Continue(ctx context.Context, frame []byte) error {
	if p == nil || p.state == nil {
		return failure("parent_closed", false)
	}
	s := p.state
	ctx, err := s.begin(ctx, false)
	if err != nil {
		return err
	}
	defer s.end()
	return s.frames.Emit(ctx, s.until, frame)
}

// Close cancels active I/O and releases every remaining pipe.
func (p *Parent) Close() error {
	if p == nil || p.state == nil {
		return failure("parent_closed", false)
	}
	s := p.state
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.closed = true
		if s.cancel != nil {
			s.cancel()
		}
		s.mu.Unlock()
		s.active.Wait()
		s.closeErr = errors.Join(s.closeChildren(), s.request.Close(), s.frames.Close())
	})
	return s.closeErr
}
