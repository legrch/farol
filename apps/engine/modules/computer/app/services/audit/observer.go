package audit

import (
	"context"
	"slices"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

// ObserveCommand is one turn of the background work.
type ObserveCommand struct{}

// ObserveResult is what the turn's write answered, empty where it wrote nothing.
type ObserveResult struct{ Recorded string }

// next publishes what is owed, does the daily retention and admits one process
// whose end to read.
func (s *Service) next() (audit.Reference, bool) {
	s.Gate.Lock()
	defer s.Gate.Unlock()
	s.publish()
	if s.Clock.Now().Sub(s.pruned) >= audit.Day {
		s.prune()
	}
	if s.Ends == nil {
		return audit.Reference{}, false
	}
	if s.known {
		return s.observer.Next(s.executions, s.Clock.Now().UnixMilli())
	}
	read := s.read(s.current())
	if read.Incomplete {
		return audit.Reference{}, false
	}
	entries := slices.DeleteFunc(slices.Clone(read.Entries), func(entry audit.Entry) bool {
		// The end of an earlier start may be in a line that cannot be read.
		return entry.Execution == nil ||
			read.Corrupt > 0 && entry.Kind == "computer_shell_start" && !read.Undamaged[entry.ID]
	})
	if read.Corrupt == 0 {
		s.executions, s.known = entries, true
	}
	return s.observer.Next(entries, s.Clock.Now().UnixMilli())
}

func (s *Service) observed(reference audit.Reference, result string) {
	s.Gate.Lock()
	defer s.Gate.Unlock()
	if result == "" {
		s.observer.Lost(reference)
		return
	}
	s.observer.Observed(reference, result)
}

// Observe reads at most one process's end and appends it. It runs no command and
// changes no result of the operation that started the process. A read that
// cannot be trusted is not asked for again. Calls do not overlap.
func (s *Service) Observe(ctx context.Context, _ ObserveCommand) (*ObserveResult, error) {
	if err := s.open(); err != nil {
		return nil, err
	}
	if err := ready(ctx); err != nil {
		return nil, err
	}
	reference, due := s.next()
	if !due {
		return &ObserveResult{}, nil
	}
	fact, found := s.Ends.ProcessEnd(ctx, reference)
	if !found {
		return &ObserveResult{}, nil
	}
	settled := fact
	settled.Damaged = false
	if ctx.Err() != nil || !audit.Admissible(reference, settled) {
		s.observed(reference, "")
		return &ObserveResult{}, nil
	}
	result := s.record(reference, fact)
	s.observed(reference, result)
	return &ObserveResult{Recorded: result}, nil
}
