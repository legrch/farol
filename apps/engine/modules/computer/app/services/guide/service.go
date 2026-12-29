// Package guide follows one explicit folder approval. A run belongs to the
// engine, so losing a window cannot interrupt or repeat a dispatched step.
package guide

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings/access"
)

type Dependencies struct {
	Settings   capability.GuideSettings
	Authority  capability.GuideAuthority
	Folder     capability.GuideFolder
	Connection capability.GuideConnection
	Resume     capability.GuideResume
	BuildID    string
	NewID      func() string
}

type run struct {
	answer   access.Answer
	stops    uint64
	lostStop *uint64
	done     chan struct{}
}

// The gate protects admission and publication only. No owner is called under it.
type Service struct {
	deps      Dependencies
	gate      chan struct{}
	closed    bool
	active    *run
	results   map[string]*run
	uncertain *uint64
}

func New(deps Dependencies) *Service {
	return &Service{deps: deps, gate: make(chan struct{}, 1), results: make(map[string]*run)}
}

func (s *Service) lock()   { s.gate <- struct{}{} }
func (s *Service) unlock() { <-s.gate }

func (s *Service) finish(r *run, answer access.Answer) {
	s.lock()
	defer s.unlock()
	r.answer = answer
	if r.lostStop != nil {
		s.uncertain = r.lostStop
	}
	s.active = nil
	close(r.done)
}

func (s *Service) begin(r *run, step access.Step) bool {
	s.lock()
	defer s.unlock()
	if s.closed {
		return false
	}
	r.answer.Step = step.Kind
	r.answer.WorkspaceID = step.WorkspaceID
	return true
}

func (s *Service) execute(ctx context.Context, step access.Step, stops uint64) capability.GuideOutcome {
	switch step.Kind {
	case "stop":
		return s.deps.Connection.StopGuide(ctx)
	case "start":
		return s.deps.Connection.StartGuide(ctx, stops)
	case "check":
		return s.deps.Folder.CheckGuide(ctx, step)
	default:
		return s.deps.Authority.ApplyGuide(ctx, step)
	}
}
