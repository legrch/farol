package audit

import "github.com/legrch/farol/apps/engine/modules/computer/domain/audit"

// forget ends what the held reads say of the log as it is now. Their pages
// stay: they are of the read, not of the log.
func (s *Service) forget() {
	for n := range s.held {
		s.held[n].Mark = ""
	}
}

// current is the owner index as last told, else as stored.
func (s *Service) current() []audit.Label {
	if s.told {
		return s.labels
	}
	return s.Repository.Labels()
}

// read is the retained log under labels: the settled entries and what nobody
// could record, the named writers' own counters excepted.
func (s *Service) read(labels []audit.Label, exclude ...string) audit.Read {
	read := s.Repository.Read(labels, append(exclude, s.Repository.Writer())...)
	read.Entries = audit.Settle(read.Entries, s.Limits.Entries)
	read.Counters.Add(s.own)
	return read
}
