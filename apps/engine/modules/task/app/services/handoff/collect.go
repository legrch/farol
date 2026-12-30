package handoff

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

const (
	collectionWindow = 12 * time.Hour
	collectionPause  = 10 * time.Second
	collectionRead   = 8 * time.Second
)

// watch joins one reader to the profile's handoff, whichever side opened it.
// It keeps no caller, lease or grant. A launch that loses its reply still wakes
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
	var next CollectCommand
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
			out, err := s.Collect(read, next)
			cancel()
			if err != nil || !out.Unfinished {
				break
			}
			next.After = out.Last
		}
		end()
	}
}

type CollectCommand struct{ After string }

type CollectResult struct {
	// Unfinished also covers a busy turnstile. Only a later look can tell.
	Unfinished bool
	Last       string
}

// Collect closes creates without a thread from the journal alone. Provider
// observations require the current publication. A released
// start can coexist with a new one. Rotate in task ID order so a missing
// turn cannot starve the next task. A terminal event alone cannot
// establish the final text, and a missing turn is never an invitation to send.
func (s *Service) Collect(ctx context.Context, c CollectCommand) (*CollectResult, error) {
	release := s.d.Lifetime.TryHold(ctx)
	if release == nil {
		return &CollectResult{Unfinished: true, Last: c.After}, nil
	}
	defer release()
	rows, err := s.d.Journal.List(ctx)
	if err != nil {
		return nil, task.ErrUnknown
	}
	held := false
	for _, row := range rows {
		if !row.Unstarted || row.Snapshot.Task.Admission.Binding.OwnerID != s.d.Origin.OwnerID {
			continue
		}
		if err := s.rejectUnstarted(ctx, row.Snapshot); err == capability.ErrHandoffHeld {
			held = true
		} else if err != nil {
			return nil, err
		}
	}
	var grant *capability.HandoffGrant
	first, chosen, count := -1, -1, 0
	for index, row := range rows {
		before := row.Snapshot
		t := before.Task
		if row.Unstarted || t.Parent != (task.Parent{}) || t.Admission.Binding.OwnerID != s.d.Origin.OwnerID ||
			t.Binding.Provider != task.Codex || before.Pending == "" && t.Lifecycle != task.Running {
			continue
		}
		if grant == nil {
			grant, err = s.granted(ctx)
			if err != nil || !grant.Control {
				return nil, task.ErrUnavailable
			}
		}
		if !s.visible(grant, t.Binding, t.Parent, t.Admission.Binding) {
			continue
		}
		count++
		if first < 0 {
			first = index
		}
		if chosen < 0 && t.ID > c.After {
			chosen = index
		}
	}
	if chosen < 0 {
		chosen = first
	}
	if chosen < 0 {
		return &CollectResult{Unfinished: held}, nil
	}
	before := rows[chosen].Snapshot
	now, _, err := s.refresh(ctx, grant, &before)
	if err != nil {
		return nil, err
	}
	return &CollectResult{Unfinished: held || now.Pending != "" || now.Task.Lifecycle == task.Running || count > 1, Last: before.Task.ID}, nil
}
