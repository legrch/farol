package claude

import (
	"context"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/claude"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

type StopCommand struct{}

// Stop seals the service before joining cleanup. A cancelled waiter leaves
// ownership with the same worker.
func (s *Service) Stop(ctx context.Context, _ StopCommand) error {
	s.mu.Lock()
	if !s.sealed {
		s.sealed = true
		close(s.ending)
	}
	joined := s.following
	s.request(ctx, claude.Runtime{})
	finished := s.finished
	s.mu.Unlock()

	timeout, stop := s.deps.Timers.Timer(shutdownLimit)
	defer stop()
	for joined != nil || finished != nil {
		select {
		case <-joined:
			joined = nil
		case <-finished:
			finished = nil
		case <-timeout:
			return domain.ErrConnectorStopUnconfirmed
		case <-ctx.Done():
			return domain.ErrConnectorStopUnconfirmed
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active != nil || s.finished != nil {
		return domain.ErrConnectorStopUnconfirmed
	}
	return nil
}

// Shutdown allows five seconds for members to leave and six for the
// bridge to close, with one second for the handoff.
const shutdownLimit = 12 * time.Second

func (s *Service) retire(r *slot) {
	if r.retiring != nil {
		return
	}
	r.retiring = make(chan struct{})
	s.show(claude.State{Phase: claude.Stopping})
	go s.deadline(r)
	if r.fence != nil {
		go func() {
			r.drain = s.fence(context.Background(), r)
			close(r.fence)
		}()
	}
}

// The deadline ends the visible wait alone. Collectors keep their original
// context and their right to report later proof.
func (s *Service) deadline(r *slot) {
	expired, stop := s.deps.Timers.Timer(5 * time.Second)
	defer stop()
	select {
	case <-r.retiring:
	case <-expired:
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.active == r && s.idle != nil && !s.expired {
			s.uncertain()
			close(s.idle)
			s.expired = true
		}
	}
}

func (s *Service) uncertain() {
	s.show(claude.State{
		Phase:               claude.Off,
		CommandsUnconfirmed: true,
		Code:                claude.CodeCommandStopUnconfirmed,
	})
}

// collect retains each receipt separately. A later reconciliation can ask
// the bridge to settle an unknown slot without replaying a confirmed close.
func (s *Service) collect(ctx context.Context, r *slot) bool {
	d := s.deps
	if r.fence != nil {
		<-r.fence
		r.fence = nil
	} else {
		r.drain = s.fence(ctx, r)
	}
	if r.published && d.Pointer.Withdraw(ctx, r.launch) == nil {
		r.published = false
	}

	// Retire endpoint files only with proof that no local reader remains.
	if r.lifecycle && r.begun && !r.gone {
		r.gone = d.Lifecycle.WaitForStop(ctx) == nil
	}
	if r.opened {
		_, err := d.Session.Close(ctx, capabilityport.CloseOrder{
			ClientGone: r.gone && !r.published,
			Ended:      connector.EndedByOwner,
		})
		r.opened = err != nil
	}
	if !r.withdrawn {
		r.withdrawn = <-r.drain == nil
		r.drain = nil
	}
	if r.lifecycle && r.gone && !r.opened && d.Lifecycle.ConfirmStop(ctx, r.stop) == nil {
		r.lifecycle = false
	}
	return !r.published && !r.opened && !r.lifecycle && r.withdrawn
}

// fence ends both admissions once and passes the command proof back to the
// worker. The worker can withdraw the pointer while collection is pending.
func (s *Service) fence(ctx context.Context, r *slot) <-chan error {
	if r.lifecycle && !r.begun {
		seen, err := s.deps.Lifecycle.BeginStop(ctx)
		if err == nil {
			r.stop = seen
			r.begun = true
		}
	}
	if r.withdrawn {
		return nil
	}
	commands := make(chan error, 1)
	go func() { commands <- s.deps.Commands.Withdraw(ctx, identity.ClaudeLocal) }()
	return commands
}
