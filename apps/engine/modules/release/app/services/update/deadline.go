package update

import (
	"time"

	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
)

// NoticeBound is how long one notice effect may stay unanswered once taken.
const NoticeBound = 5 * time.Second

// bound is the running timer of one taken notice effect.
type bound struct {
	effect uint64
	fired  <-chan time.Time
	stop   func() bool
}

// bounded effects are the notice operations, which must not hold the updater.
func bounded(kind rules.EffectKind) bool {
	return kind == rules.DescribeNotice || kind == rules.MarkSeen || kind == rules.ResolveFailure
}

// arm starts the bound of a taken effect and hands the timer to its owner.
func (s *Service) arm(effect rules.Effect) {
	if effect.ID == 0 || !bounded(effect.Kind) {
		return
	}
	fired, stop := s.timers.Timer(NoticeBound)
	if !s.keep(bound{effect: effect.ID, fired: fired, stop: stop}) {
		// Answered before the timer existed; no owner starts for it, so none can
		// outlive a Close that already returned.
		stop()
	}
}

func (s *Service) keep(taken bound) bool {
	s.gate.Lock()
	defer s.gate.Unlock()
	if _, outstanding := s.issued[taken.effect]; !outstanding {
		return false
	}
	s.bounds = append(s.bounds, taken)
	if s.watching == nil {
		s.watching = make(chan struct{})
		go s.watch(s.watching)
	} else {
		wake(s.changed)
	}
	return true
}

// watch is the one owner of the running timers. It returns when none is left.
// The rules keep at most one bounded effect in the operation lane and one
// acknowledgement beside it.
func (s *Service) watch(done chan<- struct{}) {
	defer close(done)
	for {
		s.gate.Lock()
		var stale []bound
		running := s.bounds[:0]
		for _, held := range s.bounds {
			if _, outstanding := s.issued[held.effect]; outstanding {
				running = append(running, held)
			} else {
				stale = append(stale, held)
			}
		}
		s.bounds = running
		var lane, seen bound
		if len(running) > 0 {
			lane = running[0]
		}
		if len(running) > 1 {
			seen = running[1]
		}
		idle := len(running) == 0 && len(stale) == 0
		if idle {
			s.watching = nil
		}
		s.gate.Unlock()
		if idle {
			return
		}
		for _, held := range stale {
			held.stop()
		}
		if lane.effect == 0 {
			continue
		}
		select {
		case <-lane.fired:
			s.expire(lane.effect)
		case <-seen.fired: // nil without a second bound
			s.expire(seen.effect)
		case <-s.changed:
		}
	}
}

// expire abandons an effect. An answer that won the race has already removed it,
// and one that loses it is refused.
func (s *Service) expire(effect uint64) {
	now := s.read()
	s.gate.Lock()
	defer s.gate.Unlock()
	s.reduce(now, rules.Reply{Effect: effect, Answer: rules.Expired{}})
}
