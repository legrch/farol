package selection

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type ReadQuery struct{ IncludeResult bool }
type ReadResult struct{ Thread codex.SelectedThread }

// Read opens the selection on first use and observes it through the original
// reader. A nil Service is an unselected read.
func (s *Service) Read(ctx context.Context, query ReadQuery) (*ReadResult, error) {
	if ctx == nil {
		return nil, task.ErrInvalid
	}
	if s == nil {
		return nil, task.ErrUnavailable
	}
	s.gate.Lock()
	if s.shut || s.closing || ctx.Err() != nil || s.lifetime.Err() != nil {
		s.gate.Unlock()
		return nil, task.ErrUnavailable
	}
	s.handlers++
	first := s.initDone == nil
	if first {
		s.initDone = make(chan struct{})
	}
	done := s.initDone
	s.gate.Unlock()
	defer func() {
		s.gate.Lock()
		defer s.gate.Unlock()
		s.handlers--
		if s.closing && s.handlers == 0 {
			close(s.drained)
		}
	}()
	readCtx, cancel := context.WithCancel(ctx)
	stop := s.after(s.lifetime, cancel)
	defer func() { stop(); cancel() }()
	if first {
		s.initialize(readCtx)
	}
	select {
	case <-done:
	case <-readCtx.Done():
		return nil, readCtx.Err()
	}
	s.gate.Lock()
	reader, err, closing := s.reader, s.initErr, s.closing
	s.gate.Unlock()
	if err != nil {
		return nil, err
	}
	if closing || reader == nil {
		return nil, task.ErrUnavailable
	}
	thread, err := reader.ReadSelected(readCtx, query.IncludeResult)
	// Hold the closing fence through the final disclosure decision. A cancelled
	// lifetime or late completion never becomes usable output or a drain proof.
	s.gate.Lock()
	defer s.gate.Unlock()
	if s.closing || readCtx.Err() != nil || s.lifetime.Err() != nil {
		return nil, task.ErrUnavailable
	}
	if err != nil || thread == nil {
		return nil, err
	}
	return &ReadResult{Thread: *thread}, nil
}

func (s *Service) initialize(ctx context.Context) {
	var source capability.SelectedSource
	var selected capability.SelectedSelection
	var err error
	unattempted := false
	if ctx.Err() != nil || s.lifetime.Err() != nil || s.profiles == nil || s.scratch == nil {
		err = task.ErrUnavailable
	} else {
		source, err = s.profiles.OpenSelected(ctx)
		if err == nil && source == nil {
			err = task.ErrUnavailable
		}
		if err == nil {
			var scratch store.SelectedScratch
			scratch, err = s.scratch.Open(ctx)
			if err == nil {
				selected, err = source.Select(ctx, scratch)
				// Only a successful source and scratch opening followed by this
				// exact known refusal may be separated from cleanup.
				unattempted = err == task.ErrUnavailable && selected.Reader == nil && selected.Unattempted && ctx.Err() == nil && s.lifetime.Err() == nil
			}
		}
	}
	s.gate.Lock()
	s.source, s.reader, s.initErr = source, selected.Reader, err
	s.unattempted = unattempted
	close(s.initDone)
	s.gate.Unlock()
}

// Read takes one lease, which narrows this one read: it creates no Task or Chat
// parent, and cannot grow after IO.
func (s *Slot) Read(ctx context.Context, query ReadQuery) (*ReadResult, error) {
	deadline, current, err := s.d.Lease(ctx)
	if err != nil {
		return nil, task.ErrUnavailable
	}
	readCtx, cancel := s.d.WithDeadline(ctx, deadline)
	defer cancel()
	thread, err := s.fence.Read(readCtx, peer.SelectedLease{Deadline: deadline, Current: current}, query.IncludeResult)
	if err != nil {
		return nil, err
	}
	return &ReadResult{Thread: *thread}, nil
}

// current compares the whole grant and the exact pair, then the lease.
func (f *fence) current(ctx context.Context, lease peer.SelectedLease) error {
	now, err := f.owner(ctx)
	if err != nil || now.Authority != f.published.Authority || now.Reference != f.published.Reference {
		return task.ErrUnavailable
	}
	return lease.Current(ctx)
}

// Read asks the sealed reader once, between two checks of the publication and
// lease. An answer that does not match the seal or itself proves nothing.
func (f *fence) Read(ctx context.Context, lease peer.SelectedLease, includeResult bool) (*codex.SelectedThread, error) {
	if err := f.current(ctx, lease); err != nil {
		return nil, task.ErrUnavailable
	}
	out, err := f.reader.ReadSelected(ctx, includeResult)
	if err != nil {
		return nil, err
	}
	if err = f.current(ctx, lease); err != nil {
		return nil, task.ErrUnavailable
	}
	if out == nil {
		return nil, task.ErrUnknown
	}
	completed := out.Lifecycle == task.Completed
	if out.Binding != f.published.Binding || out.Reference != f.published.Reference || out.Retained || (!includeResult && out.Text != "") ||
		(!completed && (out.Text != "" || out.ResultEvidence != "")) || (completed && out.ResultEvidence != "provider_history") {
		return nil, task.ErrUnknown
	}
	return out, nil
}
