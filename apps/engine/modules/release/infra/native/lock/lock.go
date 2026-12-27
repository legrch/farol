//go:build linux || darwin

// Package lock provides the Go counterparts of the helper's fixed update
// lock and fresh promotion lease, composed by the selected Go helper entries. It grants no install authority and does
// not replace handoff's verification of an inherited, transferred lease.
//
// Callers retain the borrowed parent, its actual named route, all other owners,
// and admission through Close. Native calls and callbacks run synchronously;
// deadlines do not prove that a blocked call returned or cleanup completed.
package lock

import (
	"context"
	"os"
	"strconv"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

// Identity contains canonical unsigned 64-bit decimal device/inode values.
type Identity struct{ Device, Inode string }
type Directory struct {
	File     *os.File
	Identity Identity
}

func canonical(s string) bool {
	if len(s) == 0 || len(s) > 20 {
		return false
	}
	n, e := strconv.ParseUint(s, 10, 64)
	return e == nil && strconv.FormatUint(n, 10) == s
}
func valid(d Directory) bool {
	return d.File != nil && canonical(d.Identity.Device) && canonical(d.Identity.Inode)
}
func bound(ctx context.Context, until time.Time) time.Time {
	if d, ok := ctx.Deadline(); ok && d.Before(until) {
		return d
	}
	return until
}

// Lease copies share one owner, operation gate and exactly-once Close. The zero
// value is invalid. Close releases only this lease's owned open description.
type Lease struct{ owner *owner }
type owner struct {
	parent             Directory
	file               *os.File
	parentPin, filePin fingerprint
	promotion          bool
	lent               bool // guarded by gate, shared across all copies
	until              time.Time
	hooks              hooks
	gate               chan struct{}
	mu                 sync.Mutex
	closing            bool
	once               sync.Once
	closeErr           error
}

// AcquireUpdate opens only "lock". Missing entries use exclusive creation and
// sync the borrowed update directory before attempting the nonblocking flock.
func AcquireUpdate(ctx context.Context, update Directory, originalUntil time.Time) (*Lease, error) {
	return acquire(ctx, update, originalUntil, false, hooks{})
}

// AcquirePromotion opens only the already-existing "promotion.lease". This is
// for the legacy flow after its original process is positively verified quit;
// never use it to repair or replace an inherited lease proof.
func AcquirePromotion(ctx context.Context, state Directory, originalUntil time.Time) (*Lease, error) {
	return acquire(ctx, state, originalUntil, true, hooks{})
}

type runner struct {
	ctx      context.Context
	until    time.Time
	o        *owner
	effected bool
}

func (r *runner) check() error {
	var c error
	if e := r.ctx.Err(); e != nil {
		c = combine(e)
	}
	if !time.Now().Before(r.until) {
		c = combine(c, context.DeadlineExceeded)
	}
	return c
}
func (r *runner) result(err error) error {
	err = combine(err, r.check())
	if err != nil && r.effected {
		c, i, _ := classify(err)
		return &Failure{Code: c, Internal: i, Uncertain: true, cause: err}
	}
	return err
}
func (o *owner) name() string {
	if o.promotion {
		return "promotion.lease"
	}
	return "lock"
}
func (o *owner) code(update, promotion string) string {
	if o.promotion {
		return promotion
	}
	return update
}

func (l *Lease) run(ctx context.Context, fn func(*runner) error) error {
	if l == nil || l.owner == nil || ctx == nil {
		return refusal("lock_input")
	}
	o := l.owner
	r := &runner{ctx: ctx, until: bound(ctx, o.until), o: o}
	if e := r.check(); e != nil {
		return e
	}
	// A separate absolute timer bounds gate waiting even when ctx.Done/Err lag.
	timer := time.NewTimer(time.Until(r.until))
	defer timer.Stop()
	select {
	case o.gate <- struct{}{}:
	case <-ctx.Done():
		if e := r.check(); e != nil {
			return e
		}
		return combine(context.Canceled)
	case <-timer.C:
		return combine(r.check(), context.DeadlineExceeded)
	}
	defer func() { <-o.gate }()
	o.mu.Lock()
	closing := o.closing
	o.mu.Unlock()
	if closing {
		return combine(refusal("lock_closed"), r.check())
	}
	if e := r.check(); e != nil {
		return e
	}
	return r.result(fn(r))
}

// Verify checks the current borrowed parent and the full held/named pinned
// identity, mode, UID, GID and link count. It neither probes another lock nor
// changes any lock, flags, offset, deadline or inheritability.
func (l *Lease) Verify(ctx context.Context) error {
	return l.run(ctx, func(r *runner) error { return r.verify() })
}

// Retain keeps the promotion after its original and the child's duplicate are
// closed, as Slot.Retain keeps the slot: with a gate of its own, for the same
// time at most, and never to be lent or retained again. Close releases only its
// own duplicate.
func (l *Lease) Retain(ctx context.Context) (*Lease, error) {
	if l == nil || l.owner == nil || !l.owner.promotion {
		return nil, refusal("lock_input")
	}
	return l.retain(ctx, (*runner).verify)
}

func (l *Lease) retain(ctx context.Context, verify func(*runner) error) (*Lease, error) {
	var held *Lease
	err := l.run(ctx, func(r *runner) error {
		o := r.o
		if o.lent {
			return refusal("lock_input")
		}
		if err := verify(r); err != nil {
			return err
		}
		if err := r.control(o.file, func(fd int) error {
			duplicate, err := unix.FcntlInt(uintptr(fd), unix.F_DUPFD_CLOEXEC, 3)
			if err != nil {
				return native(err)
			}
			held = &Lease{owner: &owner{
				parent: o.parent, file: os.NewFile(uintptr(duplicate), o.file.Name()), parentPin: o.parentPin, filePin: o.filePin,
				promotion: o.promotion, lent: true, until: r.until, hooks: o.hooks, gate: make(chan struct{}, 1),
			}}
			return nil
		}); err != nil {
			return err
		}
		return verify(r)
	})
	if err != nil {
		if held != nil {
			return nil, combine(err, held.Close())
		}
		return nil, err
	}
	return held, nil
}

// WithFile synchronously lends the same authoritative owned File, with pre/post
// verification. The callback must not close, reconfigure, retain or reenter the
// lease/File, including through duplicates. Once a promotion has been lent to
// a child, no further callback may enter. Its errors remain behind closed text.
func (l *Lease) WithFile(ctx context.Context, fn func(*os.File, Identity) error) error {
	if fn == nil {
		return refusal("lock_input")
	}
	return l.run(ctx, func(r *runner) error {
		if r.o.promotion && r.o.lent {
			return refusal("lock_input")
		}
		if e := r.verify(); e != nil {
			return e
		}
		if e := r.check(); e != nil {
			return e
		}
		e := fn(r.o.file, r.o.filePin.identity())
		var callback error
		if e != nil {
			c, i, u := classify(e)
			if i {
				c = "lock_callback"
			}
			callback = &Failure{Code: c, Internal: i, Uncertain: u, cause: e}
		}
		// Verify even after a callback failure or cancellation; all checks remain
		// synchronous. Cancellation does not let an active callback escape custody.
		return combine(callback, r.check(), r.verify())
	})
}

// StartWithPromotion lends a duplicate of the original open description for
// one synchronous child start. The callback maps it to fd5 and must neither
// close it nor retain it. The parent's original stays locked until Close.
// Once start has been entered, an error cannot prove that no child exists.
func (l *Lease) StartWithPromotion(ctx context.Context, start func(*os.File, Identity) error) error {
	if start == nil {
		return refusal("lock_input")
	}
	return l.run(ctx, func(r *runner) (result error) {
		o := r.o
		if !o.promotion || o.lent {
			return refusal("lock_input")
		}
		return r.startChild(start, (*runner).verify)
	})
}

// startChild is called under the shared owner gate. Every copy shares
// the same single attempt and Close waits for the callback to return.
func (r *runner) startChild(start func(*os.File, Identity) error, verify func(*runner) error) (result error) {
	o := r.o
	if err := verify(r); err != nil {
		return err
	}
	var duplicate *os.File
	err := r.control(o.file, func(fd int) error {
		n, e := unix.FcntlInt(uintptr(fd), unix.F_DUPFD_CLOEXEC, 3)
		if e != nil {
			return native(e)
		}
		duplicate = os.NewFile(uintptr(n), o.file.Name())
		return nil
	})
	if duplicate == nil {
		return combine(err, refusal("lock_input"))
	}
	defer func() {
		if e := duplicate.Close(); e != nil {
			result = combine(result, &Failure{Code: "lock_cleanup", Internal: true, Uncertain: true, cause: e})
		}
	}()
	if err != nil {
		return err
	}
	if err = verify(r); err != nil {
		return err
	}
	o.lent = true
	r.effected = true
	var failed error
	if e := start(duplicate, o.filePin.identity()); e != nil {
		failed = &Failure{Code: "lock_callback", Internal: true, Uncertain: true, cause: e}
	}
	return combine(failed, verify(r))
}

// Close has no cancelable wait: it must retain ownership until active native
// operations/callbacks actually return. Concurrent copies receive the same
// retained close outcome. Release is exclusively via owned File.Close, never UN.
// Confirmed cleanup does not erase a prior failed or uncertain acquire/callback
// outcome, prove private-effect persistence, or grant operation acceptance.
func (l *Lease) Close() error {
	if l == nil || l.owner == nil {
		return refusal("lock_input")
	}
	o := l.owner
	o.once.Do(func() {
		o.mu.Lock()
		o.closing = true
		o.mu.Unlock()
		o.gate <- struct{}{}
		defer func() { <-o.gate }()
		if e := o.closeFile(); e != nil {
			o.closeErr = &Failure{Code: "lock_cleanup", Internal: true, Uncertain: true, cause: e}
		}
	})
	return o.closeErr
}
