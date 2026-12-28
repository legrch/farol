package settings

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// probeLimit bounds the check of the chosen Codex. Its program has shorter limits
// of its own, and the file is read in full before and after it.
const probeLimit = time.Minute

// probing is the one check of the chosen Codex that this service makes by itself,
// read and written under mu.
type probing struct {
	// begun says that the check was asked for. There is no second one, whatever
	// became of it.
	begun bool
	// end gives up what is under way and over is closed once it ended. Both are nil
	// where nothing is.
	end  context.CancelFunc
	over chan struct{}
}

// startProbe has the chosen Codex checked beside a caller that waits for none of
// it: what was proven of it is held in memory only, so each engine asks once more.
// Where nothing is chosen or wanted, the next publication looks again.
func (s *Service) startProbe(ctx context.Context) {
	s.mu.lock()
	defer s.mu.unlock()
	if s.deps.Codex == nil || s.stopped || s.probing.begun || s.probing.over != nil {
		return
	}
	ctx, end := context.WithCancel(context.WithoutCancel(ctx))
	over := make(chan struct{})
	s.probing.end, s.probing.over = end, over
	go func() {
		defer func() {
			end()
			s.mu.lock()
			s.probing.end, s.probing.over = nil, nil
			s.mu.unlock()
			close(over)
		}()
		s.probe(ctx)
	}()
}

// probe looks which Codex is to be checked, has it checked outside every lock and
// takes what was found. A check that fails or is given up is told to nobody.
func (s *Service) probe(ctx context.Context) {
	shown, err := s.Snapshot(ctx, SnapshotQuery{})
	if err != nil {
		return
	}
	chosen := s.unproven(shown.Document)
	if chosen == nil || !s.beginProbe() {
		return
	}
	bounded, done := s.deps.WithTimeout(ctx, probeLimit)
	defer done()
	begun := s.deps.Now()
	found, refused, err := s.deps.Codex.Check(bounded, *chosen)
	if refused != nil && s.deps.Refusals != nil && ctx.Err() == nil {
		s.deps.Refusals.Refused(ctx, *refused, s.deps.Now().Sub(begun))
	}
	if err == nil {
		s.remeasure(ctx, found)
	}
}

// beginProbe spends the one check, false where the service was stopped before.
func (s *Service) beginProbe() bool {
	s.mu.lock()
	defer s.mu.unlock()
	s.probing.begun = !s.stopped
	return s.probing.begun
}

// remeasure takes a check nobody asked for, and tells the publication in force
// where that is to carry it. Nothing is saved or withdrawn for it. Under an update
// it is dropped; until ctx ends it waits for the turn.
func (s *Service) remeasure(ctx context.Context, found settings.Checked) {
	if s.deps.Work != nil {
		leave, begun := s.deps.Work()
		if !begun {
			return
		}
		defer leave()
	}
	select {
	case s.turn <- struct{}{}:
	case <-ctx.Done():
		return
	}
	defer s.turn.unlock()
	if ctx.Err() != nil || !s.readable() {
		return
	}
	if current := s.current(); current == nil || !s.recheck(current, found) {
		return
	}
	if s.authority != nil && !s.lost() && s.behind() {
		// Where it cannot be told now, the next write or publication carries it.
		_ = s.amending(ctx)
	}
	s.mu.lock()
	s.mark()
	s.mu.unlock()
	s.judge()
}
