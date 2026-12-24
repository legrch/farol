// Package stage owns the retained Computer descriptor a self-test staging
// attempt borrows from the qualified profile.
package stage

import (
	"context"
	"errors"
	"strconv"
	"sync"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/pkg/profile"
)

// Owner retains the qualified profile for one synchronous staging
// attempt at a time. It is not a process fence or authority to publish. The
// caller must separately establish staging eligibility and the original lease.
// Callbacks must not call Close or reenter this owner.
type Owner struct {
	mu       sync.Mutex
	profile  *profile.Qualified
	closed   bool
	active   chan struct{}
	closeErr error
	release  func(int) error
}

// New retains the qualified profile. A nil profile is unavailable.
func New(qualified *profile.Qualified) (*Owner, error) {
	if qualified == nil {
		return nil, profile.Fail(profile.Unavailable)
	}
	return &Owner{profile: qualified, release: closeDescriptor}, nil
}

// run registers before borrowing, so Close joins the actual callback and fd
// close, not merely cancellation of its context. No owner mutex is held while
// native code or a publication callback executes.
func (o *Owner) run(ctx context.Context, use func(context.Context, int, profile.Root) error) (err error) {
	if o == nil || ctx == nil || ctx.Err() != nil || use == nil {
		return profile.Fail(profile.Unavailable)
	}
	o.mu.Lock()
	if o.closed || o.active != nil || o.closeErr != nil || o.release == nil {
		o.mu.Unlock()
		return profile.Fail(profile.Unavailable)
	}
	done := make(chan struct{})
	o.active = done
	o.mu.Unlock()
	fd := -1
	defer func() {
		if fd >= 0 {
			if closeErr := o.release(fd); closeErr != nil {
				err = errors.Join(err, closeErr)
				o.mu.Lock()
				o.closeErr = errors.Join(o.closeErr, closeErr)
				o.mu.Unlock()
			}
		}
		o.mu.Lock()
		o.active = nil
		close(done)
		o.mu.Unlock()
	}()
	var root profile.Root
	fd, root, err = duplicateDescriptor(o.profile)
	if err != nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	err = use(ctx, fd, root)
	// Losing the original profile after a possible effect remains visible to
	// the caller, which owns the original publication/UNKNOWN classification.
	_, _, checkErr := o.profile.Roots()
	return errors.Join(err, checkErr)
}

// Run lends the descriptor with its root as the Computer workspace ports
// name it: the device and inode in decimal. A nil use is unavailable before
// anything is borrowed.
func (o *Owner) Run(ctx context.Context, use func(context.Context, int, port.Root) error) error {
	if use == nil {
		return profile.Fail(profile.Unavailable)
	}
	return o.run(ctx, func(ctx context.Context, fd int, root profile.Root) error {
		return use(ctx, fd, port.Root{Path: root.Path, Device: strconv.FormatUint(root.Device, 10), Inode: strconv.FormatUint(root.Inode, 10)})
	})
}

// Close refuses further attempts and joins the active one, with its
// descriptor close. It reports every descriptor close that went unconfirmed.
func (o *Owner) Close() error {
	if o == nil {
		return nil
	}
	o.mu.Lock()
	o.closed = true
	done := o.active
	o.mu.Unlock()
	if done != nil {
		<-done
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.closeErr
}
