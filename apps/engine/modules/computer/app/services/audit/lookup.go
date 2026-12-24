package audit

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

// What a lookup answers. Only found proves anything.
const (
	Found       = "found"
	Unavailable = "unavailable"
	Incomplete  = "incomplete"
	NotRetained = "not_retained"
)

// LookupQuery names one retained read diagnostic. Authorize is the current path
// authority of the caller: it grants a binding, or an empty value.
type LookupQuery struct {
	Writer                               string
	Counters                             []byte
	RequestID, WorkspaceID, RelativePath string
	Authorize                            func(context.Context) string
}

// LookupResult is the diagnostic where Status is found.
type LookupResult struct {
	Status        string
	Stage, Reason string
}

func status(value string) (*LookupResult, error) { return &LookupResult{Status: value}, nil }

// incomplete reports a view that cannot prove that a record is the only one or
// that there is none.
func (s *Service) incomplete(writer string, counters []byte) (entries []audit.Entry, incomplete bool) {
	s.Gate.Lock()
	defer s.Gate.Unlock()
	// A writer sends its counts only while the log does not hold them as they
	// are: sent ones replace the stored ones, and otherwise those count.
	value, sent := audit.ParseCounters(counters)
	var exclude []string
	if sent {
		exclude = []string{writer}
	}
	read := s.read(s.current(), exclude...)
	read.Counters.Add(value)
	return read.Entries, read.Incomplete || read.Corrupt > 0 || read.Counters.WriteFailures > 0 ||
		read.Counters.DroppedEntries > 0 || len(read.Entries) >= s.Limits.Entries
}

// Lookup finds one retained diagnostic under an authority that holds both before
// and after the search. No file of a workspace is opened.
func (s *Service) Lookup(ctx context.Context, query LookupQuery) (*LookupResult, error) {
	if err := s.open(); err != nil {
		return nil, err
	}
	if ready(ctx) != nil || query.Authorize == nil || !audit.RequestID(query.RequestID) {
		return status(Unavailable)
	}
	binding := query.Authorize(ctx)
	if !audit.Binding(binding) {
		return status(Unavailable)
	}
	entries, incomplete := s.incomplete(query.Writer, query.Counters)
	if incomplete {
		return status(Incomplete)
	}
	s.Gate.Lock()
	labels := s.current()
	s.Gate.Unlock()
	identity, ok := audit.Workspace(labels, query.WorkspaceID, query.RelativePath)
	if !ok {
		return status(Unavailable)
	}
	matches := audit.Diagnosed(entries, query.RequestID, identity, query.RelativePath)
	switch {
	// No authorization is begun for a caller that has left.
	case ctx.Err() != nil || query.Authorize(ctx) != binding:
		return status(Unavailable)
	case len(matches) > 1:
		return status(Incomplete)
	case len(matches) == 0:
		return status(NotRetained)
	case matches[0].DiagnosticBinding == nil || *matches[0].DiagnosticBinding != binding:
		return status(Unavailable)
	}
	diagnostic := matches[0].ReadDiagnostic
	return &LookupResult{Status: Found, Stage: diagnostic.Stage, Reason: diagnostic.Reason}, nil
}
