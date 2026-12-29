package audit

import (
	"slices"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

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
