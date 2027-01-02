// Package claude owns the local connector from the saved choice through engine shutdown.
// Failed attempts belong to the saved choice and policy, even after the slot closes.
// Shutdown joins the follower and worker before the engine releases their dependencies.
package claude

import (
	"context"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/gate"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/claude"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

type Deps struct {
	Publication capabilityport.Acknowledged
	Settings    capabilityport.LocalSettings
	Projection  capabilityport.ClaudeChanges
	View        capabilityport.OwnerApprovals
	Session     capabilityport.StartSession
	Lifecycle   capabilityport.StartLifecycle
	Commands    capabilityport.LocalCommands
	Pointer     repoport.ClaudeLaunch
	Entry       capabilityport.LocalEntry
	Timers      clientport.Timers
	Root        string
	BuildID     string
	IDs         clientport.FreshIDs
}

type Service struct {
	deps      Deps
	mu        gate.Lock
	state     claude.State
	changed   chan struct{}
	sealed    bool
	following chan struct{}
	ending    context.Context
	seal      context.CancelFunc
	issued    uint64
	accepted  uint64
	wanted    claude.Runtime
	active    *slot
	failure   string
	failed    claude.Runtime
	expired   bool
	idle      chan struct{}
	// The page can leave at the deadline. Shutdown waits for the worker.
	finished chan struct{}
}

// The gate protects retirement and the handoff of admission before publication.
// Only the worker settles the slot. A later enable cannot undo retirement.
type slot struct {
	choice    claude.Runtime
	retiring  chan struct{}
	fence     chan struct{}
	drain     <-chan error
	opened    bool
	commands  bool
	lifecycle bool
	published bool
	launch    claude.Launch
	stop      connector.StartRevision
	begun     bool
	gone      bool
	withdrawn bool
}

func New(deps Deps) *Service {
	ending, seal := context.WithCancel(context.Background())
	return &Service{
		deps: deps,
		mu:   gate.New(),
		state: claude.State{
			Generation: 1,
			Phase:      claude.Off,
		},
		changed: make(chan struct{}),
		ending:  ending,
		seal:    seal,
	}
}

func (s *Service) show(next claude.State) {
	if state := s.state.Next(next); state != s.state {
		s.state = state
		close(s.changed)
		s.changed = make(chan struct{})
	}
}

// request runs under the gate. There is only one worker, even after the
// deadline releases callers waiting for evidence.
func (s *Service) request(ctx context.Context, wanted claude.Runtime) <-chan struct{} {
	if s.failure != "" && !wanted.SupersedesFailure(s.failed) {
		return s.worker(ctx)
	}
	s.failure = ""
	s.failed = claude.Runtime{}
	s.wanted = wanted
	if s.active != nil && !s.active.choice.Same(wanted) {
		s.retire(s.active)
	}
	return s.worker(ctx)
}

func (s *Service) worker(ctx context.Context) <-chan struct{} {
	if s.idle == nil {
		s.idle = make(chan struct{})
		s.finished = make(chan struct{})
		go s.drive(context.WithoutCancel(ctx))
	}
	return s.idle
}

func (s *Service) finish() {
	if !s.expired {
		close(s.idle)
	}
	s.expired = false
	s.idle = nil
	close(s.finished)
	s.finished = nil
}

func (s *Service) wait(ctx context.Context, idle <-chan struct{}) error {
	select {
	case <-idle:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Service) drive(ctx context.Context) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for {
		current := s.active
		switch {
		case current != nil && current.retiring != nil:
			s.mu.Unlock()
			settled := s.collect(ctx, current)
			s.mu.Lock()
			if !settled {
				if !current.withdrawn || (current.lifecycle && !current.opened) {
					s.uncertain()
				} else {
					s.show(claude.State{
						Phase: claude.Unavailable,
						Code:  claude.CodeStartUnknown,
					})
				}
				s.finish()
				return
			}
			close(current.retiring)
			s.active = nil
			s.show(claude.State{Phase: claude.Off})
		case current != nil:
			s.finish()
			return
		case !s.wanted.Enabled():
			if s.failure != "" {
				s.show(claude.State{
					Phase: claude.Unavailable,
					Code:  s.failure,
				})
			} else {
				s.show(claude.State{Phase: claude.Off})
			}
			s.finish()
			return
		default:
			current = &slot{
				choice:    s.wanted,
				withdrawn: true,
			}
			s.active = current
			s.show(claude.State{Phase: claude.Starting})
			s.mu.Unlock()
			code := s.start(ctx, current)
			s.mu.Lock()
			if current.retiring == nil && code == "" {
				s.show(claude.State{
					Phase:    claude.Ready,
					Commands: current.commands,
				})
				s.finish()
				return
			}
			// A pause or a new receipt can retire the slot during a failed
			// attempt. Only a different grant or policy permits a fresh start.
			if code != "" && !s.wanted.SupersedesFailure(current.choice) {
				s.failure = code
				s.failed = current.choice
				s.wanted = claude.Runtime{}
			}
			if current.opened {
				s.retire(current)
			} else {
				if current.retiring != nil {
					close(current.retiring)
				}
				s.active = nil
			}
		}
	}
}
