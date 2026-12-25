package selection

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type ReadQuery struct{ IncludeResult bool }
type ReadResult struct{ Thread client.SelectedThread }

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
