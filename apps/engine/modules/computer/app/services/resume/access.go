package resume

import "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"

// Guide can look at the right to resume without taking it.
type Guide struct{ owner *Service }

func NewGuide(owner *Service) Guide { return Guide{owner} }

var _ capability.GuideResume = Guide{}

func (g Guide) OwesGuide() bool {
	s := g.owner
	s.mu.lock()
	defer s.mu.unlock()
	return !s.closed && s.stopping == 0 && s.endedBy == byChange
}
