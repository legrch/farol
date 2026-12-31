package handoff

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
)

// Wake resumes an open reader when the published selection changes. Opening
// always schedules the first look, so an earlier notification needs no queue.
func (r *Run) Wake() {
	if r == nil {
		return
	}
	r.mu.lock()
	defer r.mu.unlock()
	if !r.closed && r.stopReading != nil {
		r.signal()
	}
}

const (
	collectionWindow = 12 * time.Hour
	collectionPause  = 10 * time.Second
	collectionRead   = 20 * time.Second
)

// watch joins one reader to the profile's handoff, whichever side opened it.
// It keeps no caller or lease, and of a grant only the one of its last look, which
// is rechecked before it is used again. A launch that loses its reply still wakes
// the reader, even if it arrived during the last look at an empty journal.
func (r *Run) watch(s *Service) {
	if !r.rights.See || !r.rights.Create && !r.rights.Control {
		return
	}
	r.mu.lock()
	defer r.mu.unlock()
	if r.closed {
		return
	}
	if r.stopReading == nil {
		ctx, cancel := context.WithCancel(context.Background())
		r.stopReading = cancel
		r.wake = make(chan struct{}, 1)
		r.calls.add()
		go r.collect(ctx, s)
	}
	r.signal()
}

// signal coalesces notifications under the run lock.
func (r *Run) signal() {
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

// collect sleeps without polling when nothing is outstanding. Each opening,
// publication or dispatch gives unfinished work a bounded window, never a new execution.
func (r *Run) collect(ctx context.Context, s *Service) {
	defer r.leave(false)
	var after string
	var kept *capability.HandoffGrant
	for {
		select {
		case <-ctx.Done():
			return
		case <-r.wake:
		}
		window, end := r.within(ctx, r.clock.Now().Add(collectionWindow))
		for window.Err() == nil {
			// The caller that woke the reader asks first. A look of the reader
			// would hold the turnstile and leave that caller with saved progress.
			wait, resume := r.within(window, r.clock.Now().Add(collectionPause))
			woken := false
			select {
			case <-wait.Done():
			case <-r.wake:
				woken = true
				end()
				window, end = r.within(ctx, r.clock.Now().Add(collectionWindow))
			}
			resume()
			if woken || window.Err() != nil {
				continue
			}
			read, cancel := r.within(window, r.clock.Now().Add(collectionRead))
			out, err := s.d.Observation.Sweep(read, after, kept)
			cancel()
			if err != nil {
				break
			}
			kept = out.Grant
			if !out.Unfinished {
				break
			}
			after = out.Last
		}
		end()
	}
}
