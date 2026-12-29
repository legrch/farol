package selection

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type CloseCommand struct{}

type CloseResult struct{}

// Close spends one fixed first budget, independent of any request: the caller's
// context can neither shorten nor renew it. Repeated callers observe the same
// work and result. The worker retains a late original opening even after an
// unproved deadline. A nil Service has nothing to close.
func (s *Service) Close(context.Context, CloseCommand) (*CloseResult, error) {
	if s == nil {
		return &CloseResult{}, nil
	}
	s.gate.Lock()
	if !s.closing {
		s.closing = true
		s.cancel()
		if s.handlers == 0 {
			close(s.drained)
		}
		s.closeDone = make(chan struct{})
		ctx, cancel := s.timeout(context.Background(), cleanupBudget)
		s.closeContext = ctx
		go s.cleanup(ctx, cancel)
	}
	done, ctx := s.closeDone, s.closeContext
	s.gate.Unlock()
	select {
	case <-done:
	default:
		select {
		case <-done:
		case <-ctx.Done():
			s.gate.Lock()
			// Completed proof wins over a simultaneous deadline. Otherwise the
			// original unknown outcome survives every later exit observation.
			select {
			case <-done:
			default:
				s.closeErr = task.ErrUnknown
			}
			s.gate.Unlock()
		}
	}
	s.gate.Lock()
	defer s.gate.Unlock()
	if s.closeErr != nil {
		return nil, s.closeErr
	}
	return &CloseResult{}, nil
}

type ShutCommand struct{}

type ShutResult struct{}

// Shut takes no read any more, waits for an opening already under way and
// releases nothing. The run shuts the read before it ends a lifetime the read
// shares: an opening that met an ended lifetime would keep that failure, and its
// cleanup could never call the read joined. An opening that outlasts the wait,
// which the caller's context neither shortens nor renews, is unknown. A nil
// Service has nothing to shut.
func (s *Service) Shut(context.Context, ShutCommand) (*ShutResult, error) {
	if s == nil {
		return &ShutResult{}, nil
	}
	s.gate.Lock()
	s.shut = true
	opening := s.initDone
	s.gate.Unlock()
	if opening == nil {
		return &ShutResult{}, nil
	}
	ctx, cancel := s.timeout(context.Background(), cleanupBudget)
	defer cancel()
	select {
	case <-opening:
		return &ShutResult{}, nil
	case <-ctx.Done():
		return nil, task.ErrUnknown
	}
}

func (s *Service) cleanup(ctx context.Context, cancel context.CancelFunc) {
	defer cancel()
	s.gate.Lock()
	opening := s.initDone
	s.gate.Unlock()
	if opening != nil {
		// Await the ORIGINAL registration, even if the bounded caller already
		// returned unknown. Late cleanup still receives the expired first budget.
		<-opening
	}
	s.gate.Lock()
	source, initialization := s.source, s.initErr
	if s.unattempted {
		// Selection remains sticky in initErr. This one proved refusal had no
		// client of its own to close; actual source close, handler drain, physical release
		// and the original deadline still independently determine cleanup.
		initialization = nil
	}
	s.gate.Unlock()
	var clientErr error
	if source != nil {
		clientErr = source.Close(ctx)
	}
	joined := store.SelectedJoins{OriginalClientExit: clientErr == nil && (source != nil || initialization == nil)}
	select {
	case <-s.drained:
		joined.ReadHandlersDrained = true
	default:
		select {
		case <-s.drained:
			joined.ReadHandlersDrained = true
		case <-ctx.Done():
		}
	}
	var scratchErr error
	if s.scratch != nil {
		scratchErr = s.scratch.Close(ctx, joined)
	}
	s.gate.Lock()
	s.closeErr = errors.Join(s.closeErr, initialization, clientErr, scratchErr)
	// The clock decides too: a late finish must not pass while the deadline's
	// notification is still on its way.
	deadline, bounded := ctx.Deadline()
	if ctx.Err() != nil || bounded && !s.now().Before(deadline) || !joined.OriginalClientExit || !joined.ReadHandlersDrained {
		s.closeErr = errors.Join(task.ErrUnknown, s.closeErr)
	}
	close(s.closeDone)
	s.gate.Unlock()
}
