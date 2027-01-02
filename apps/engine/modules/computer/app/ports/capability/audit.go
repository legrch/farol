package capability

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

type RetainedParams struct {
	Writer string
	Labels []audit.Label
}

// RetainedLog reads the retained operations log under the given workspace
// names, with what nobody could record. The counts the named writer saved are
// left out: its owner holds newer ones.
type RetainedLog interface {
	Retained(context.Context, RetainedParams) (audit.Read, error)
}

type AppendParams struct {
	Writer   string
	Items    []audit.Item
	Counters []byte
	GivenUp  func() bool
}

type AppendResult struct {
	Entries []string
	Saved   bool
}

type FlushParams struct {
	Writer   string
	Counters []byte
}

type LabelParams struct {
	Set        bool
	Workspaces []audit.Label
}

type LabelResult struct {
	Current []audit.Label
	Saved   bool
}

type LookupParams struct {
	Query     audit.LookupQuery
	Authorize func(context.Context) string
}

type LookupResult struct {
	Status string
	Stage  string
	Reason string
}

type SnapshotParams struct {
	Writer string
	Known  string
	Cursor string
}

// AuditLog is the owner of the operations log. An entry whose write is not
// confirmed is reported unknown and never written again.
type AuditLog interface {
	RetainedLog

	// Append stores what a writer recorded. GivenUp tells whether the answer was
	// given up, and is nil where the writer always waits.
	Append(context.Context, AppendParams) (*AppendResult, error)
	// Flush stores what is left of a writer.
	Flush(context.Context, FlushParams) (saved bool, err error)
	// Label uses Workspaces when Set is true and returns the current names.
	Label(context.Context, LabelParams) (*LabelResult, error)
	// Lookup finds one retained diagnostic under the authority that Authorize answers.
	Lookup(context.Context, LookupParams) (*LookupResult, error)
	// Lost counts rows that never reached the log.
	Lost(audit.Counters)
	// Notice writes the notice of each interrupted command once.
	Notice(ctx context.Context) (recorded bool, err error)
	// Observe reads at most one process's end and appends it.
	Observe(ctx context.Context) (recorded string, err error)
	// Snapshot is one page of the retained log.
	Snapshot(context.Context, SnapshotParams) (*audit.Page, error)
	// Stop writes the start of the core's own stop, Stopped its end.
	Stop(ctx context.Context) (recorded bool, err error)
	Stopped(ctx context.Context, confirmed bool) (recorded bool, err error)
}
