package audit

import (
	"slices"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

// unknownLimit is how many uncertain observations one lifetime fences before it
// records no more.
const unknownLimit = 1024

// record appends the end of one process to the log that holds its start:
// recorded, duplicate, conflict, unavailable (nothing was written) or unknown.
// An uncertain write is never repeated.
func (s *Service) record(reference audit.Reference, fact audit.Fact) string {
	s.Gate.Lock()
	defer s.Gate.Unlock()
	if !audit.Admissible(reference, fact) {
		return audit.Unavailable
	}
	key := audit.Named(fact.BuildID, fact.RuntimeID, fact.OperationID)
	if s.unknown[key] {
		return audit.AppendUnknown
	}
	if len(s.unknown) >= unknownLimit {
		return audit.Unavailable
	}
	read := s.read(s.current())
	of := func(kind string) func(audit.Entry) bool {
		return func(entry audit.Entry) bool { return entry.Kind == kind && audit.About(entry, fact) }
	}
	// A damaged line can hold the end only of a process started before it.
	if read.Incomplete || !slices.ContainsFunc(read.Entries, func(entry audit.Entry) bool {
		return read.TrustedStart(entry) && audit.About(entry, fact)
	}) {
		return audit.Unavailable
	}
	if n := slices.IndexFunc(read.Entries, of("computer.process.terminal")); n >= 0 {
		return audit.Repeat(read.Entries[n], fact)
	}
	entry, ok := audit.Terminal(s.Repository.NewID(), s.Clock.Now().UnixMilli(), reference, fact)
	if !ok {
		return audit.Unavailable
	}
	if s.add([]audit.Entry{entry}) != nil {
		s.unknown[key] = true
		s.failed(1)
		return audit.AppendUnknown
	}
	s.prune()
	if !slices.ContainsFunc(s.read(s.current()).Entries, func(each audit.Entry) bool { return each.ID == entry.ID }) {
		s.unknown[key] = true
		return audit.AppendUnknown
	}
	return "recorded"
}
