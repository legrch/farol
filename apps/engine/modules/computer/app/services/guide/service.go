// Package guide follows one explicit folder approval. A run belongs to the
// engine, so losing a window cannot interrupt or repeat a dispatched step.
package guide

import (
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings/access"
)

type Dependencies struct {
	Settings   capability.SettingsRecord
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

func (s *Service) lock() {
	s.gate <- struct{}{}
}

func (s *Service) unlock() {
	<-s.gate
}
