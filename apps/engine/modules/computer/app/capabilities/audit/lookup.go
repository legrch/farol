package audit

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

// Lookup finds one retained diagnostic under an authority that holds both before
// and after the search. No file of a workspace is opened.
func (c *Capability) Lookup(ctx context.Context, query audit.LookupQuery, authorize func(context.Context) string) (status, stage, reason string, err error) {
	if err := c.open(); err != nil {
		return "", "", "", err
	}
	if ready(ctx) != nil || authorize == nil || !query.Client.Valid() || !audit.RequestID(query.RequestID) {
		return only(audit.Unavailable)
	}
	binding := authorize(ctx)
	if !audit.Binding(binding) {
		return only(audit.Unavailable)
	}
	entries, incomplete := c.incomplete(query.Writer, query.Counters)
	if incomplete {
		return only(audit.Incomplete)
	}
	c.Gate.Lock()
	labels := c.current()
	c.Gate.Unlock()
	workspace, ok := audit.Workspace(labels, query.WorkspaceID, query.RelativePath)
	if !ok {
		return only(audit.Unavailable)
	}
	matches := audit.Diagnosed(entries, audit.SourceOf(query.Client), query.RequestID, workspace, query.RelativePath)
	switch {
	// No authorization is begun for a caller that has left.
	case ctx.Err() != nil || authorize(ctx) != binding:
		return only(audit.Unavailable)
	case len(matches) > 1:
		return only(audit.Incomplete)
	case len(matches) == 0:
		return only(audit.NotRetained)
	case matches[0].DiagnosticBinding == nil || *matches[0].DiagnosticBinding != binding:
		return only(audit.Unavailable)
	}
	diagnostic := matches[0].ReadDiagnostic
	return audit.Found, diagnostic.Stage, diagnostic.Reason, nil
}

// only is an answer that holds its status alone.
func only(value string) (status, stage, reason string, err error) {
	return value, "", "", nil
}

// incomplete reports a view that cannot prove that a record is the only one or
// that there is none.
func (c *Capability) incomplete(writer string, counters []byte) (entries []audit.Entry, incomplete bool) {
	c.Gate.Lock()
	defer c.Gate.Unlock()
	// A writer sends its counts only while the log does not hold them as they
	// are: sent ones replace the stored ones, and otherwise those count.
	value, sent := audit.ParseCounters(counters)
	var exclude []string
	if sent {
		exclude = []string{writer}
	}
	read := c.read(c.current(), exclude...)
	read.Counters.Add(value)
	return read.Entries, read.Incomplete || read.Corrupt > 0 || read.Counters.WriteFailures > 0 ||
		read.Counters.DroppedEntries > 0 || len(read.Entries) >= c.Limits.Entries
}
