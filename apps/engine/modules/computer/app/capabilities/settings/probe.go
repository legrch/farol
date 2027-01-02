package settings

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// probeLimit bounds the check of the chosen Codex that nobody asked for. Its program has shorter limits
// of its own, and the file is read in full before and after it.
const probeLimit = time.Minute

// probing is the one check of the chosen Codex that this owner makes by itself,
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
func (s *Capability) startProbe(ctx context.Context) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.deps.Codex == nil || s.stopped || s.probing.begun || s.probing.over != nil {
		return
	}
	ctx, end := context.WithCancel(context.WithoutCancel(ctx))
	over := make(chan struct{})
	s.probing.end, s.probing.over = end, over
	go func() {
		defer func() {
			end()
			s.mu.Lock()
			s.probing.end, s.probing.over = nil, nil
			s.mu.Unlock()
			close(over)
		}()
		s.probe(ctx)
	}()
}

// probe looks which Codex is to be checked, has it checked outside every lock and
// takes what was found. A check that fails or is given up is told to nobody.
func (s *Capability) probe(ctx context.Context) {
	shown := s.Snapshot(ctx)
	// The look at what is owed may last, and the owner may choose meanwhile.
	if s.unproven(shown.Document) == nil {
		return
	}
	chosen := s.beginProbe()
	if chosen == nil {
		return
	}
	bounded, done := s.deps.WithTimeout(ctx, probeLimit)
	defer done()
	begun := s.deps.Now()
	checked, err := s.deps.Codex.Check(bounded, settings.CodexPick{
		Path:     chosen.ExecutablePath,
		Expected: chosen,
	})
	if checked != nil && checked.Refused != nil && s.deps.Refusals != nil && ctx.Err() == nil {
		s.deps.Refusals.Write(ctx, audit.CodexRefusal(checked.Refused.Proof, checked.Refused.Code, s.deps.Now().Sub(begun)))
	}
	if err == nil {
		s.remeasure(ctx, checked.Found)
	}
}

// beginProbe spends the one check on the Codex that is chosen at this moment. It
// answers nil and spends nothing where the owner was stopped, the file cannot be
// read, or the owner chose none or had it measured since.
func (s *Capability) beginProbe() *settings.Codex {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped {
		return nil
	}
	shown := s.shown()
	if shown.Unread {
		return nil
	}
	chosen := settings.Unmeasured(shown.Document, s.measured.held)
	s.probing.begun = chosen != nil
	return chosen
}

// remeasure takes a check nobody asked for, and tells the publication in force
// where that is to carry it. Nothing is saved or withdrawn for it. Until ctx ends it waits for the turn.
func (s *Capability) remeasure(ctx context.Context, found settings.Checked) {
	select {
	case s.turn <- struct{}{}:
	case <-ctx.Done():
		return
	}
	defer s.turn.Unlock()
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
	s.mu.Lock()
	s.mark()
	s.mu.Unlock()
	s.judge()
}
