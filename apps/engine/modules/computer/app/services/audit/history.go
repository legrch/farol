package audit

import "github.com/legrch/farol/apps/engine/modules/computer/domain/audit"

// held is one read of the log, kept so that its pages agree with each other.
type held struct {
	revision string
	// rows are the entries as read and entries as they are sent. A row that
	// reads as it did in the read before keeps the same bytes, by which it is
	// known in a delta.
	rows       []audit.Entry
	entries    [][]byte
	counters   []byte
	corrupt    int64
	incomplete bool
	// names is the digest of the workspace names the rows were resolved under.
	names string
	// mark is the state of the log this was read from, empty where the read
	// stands for no later one. While the state is that one, from the time of
	// the read until until, the log reads the same.
	mark        string
	from, until int64
	// delta is what a reader of the revision since lacked of this read when it
	// was last answered so.
	since string
	delta [][]byte
}

// forget ends what the held reads say of the log as it is now. Their pages
// stay: they are of the read, not of the log.
func (s *Service) forget() {
	for n := range s.held {
		s.held[n].mark = ""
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
