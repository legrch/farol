package work

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
)

// BeginCommand is the task to run.
type BeginCommand struct{ Work Task }

// BeginResult names the work for Wait.
type BeginResult struct{ Work string }

// Begin starts a piece of work and names it. The work outlives the caller.
func (s *Service) Begin(_ context.Context, command BeginCommand) (*BeginResult, error) {
	task := command.Work
	if task.run == nil {
		return nil, errNoTask
	}
	id, err := s.NewID()
	if err != nil {
		return nil, ErrUnavailable
	}
	ctx, stop := context.WithCancel(context.Background())
	next := &work{id: id, online: task.online, stop: stop, changed: make(chan struct{}), done: make(chan struct{})}
	s.Gate.Lock()
	defer s.Gate.Unlock()
	line, ended := &s.last, s.shut
	if task.beside {
		line, ended = &s.aside, ended || s.swept
	}
	if ended || *line != nil && !(*line).over {
		stop()
		return nil, ErrBusy
	}
	*line = next
	if task.online && s.cancelled {
		task.run = func(context.Context, progress) (any, error) { return nil, delivery.Refuse(delivery.Cancelled) }
	}
	go s.perform(ctx, next, task)
	return &BeginResult{Work: id}, nil
}

func (s *Service) perform(ctx context.Context, w *work, task Task) {
	defer w.stop()
	result, err := task.run(ctx, progress{
		received: func(bytes int64) {
			s.Gate.Lock()
			defer s.Gate.Unlock()
			w.received = bytes
			if w.stage == "" {
				w.stage = Transferring
				w.step()
			}
		},
		verifying: func() {
			s.Gate.Lock()
			defer s.Gate.Unlock()
			w.verified, w.stage = true, Verifying
			w.step()
		},
	})
	var failure *delivery.Failure
	if err != nil && !errors.As(err, &failure) {
		failure = delivery.Uncertain(delivery.StagingUnknown)
	}
	s.Gate.Lock()
	defer s.Gate.Unlock()
	// Whatever a stopped request says, it was the desktop that gave up.
	if failure != nil && !failure.Unknown && w.online && s.cancelled && !w.verified {
		failure = delivery.Refuse(delivery.Cancelled)
	}
	w.result, w.failure, w.over = result, failure, true
	close(w.done)
}
