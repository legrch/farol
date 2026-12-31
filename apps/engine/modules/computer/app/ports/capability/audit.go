package capability

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

// RetainedLog reads the retained operations log under the given workspace
// names, with what nobody could record. The counts the named writer saved are
// left out: its owner holds newer ones.
type RetainedLog interface {
	Retained(ctx context.Context, writer string, labels []audit.Label) (audit.Read, error)
}

// AuditLog is the owner of the operations log. An entry whose write is not
// confirmed is reported unknown and never written again.
type AuditLog interface {
	RetainedLog

	// Append stores what a writer recorded. givenUp tells whether the answer was
	// given up, and is nil where the writer always waits.
	Append(ctx context.Context, writer string, items []audit.Item, counters []byte, givenUp func() bool) (entries []string, saved bool, err error)
	// Flush stores what is left of a writer.
	Flush(ctx context.Context, writer string, counters []byte) (saved bool, err error)
	// Label takes the owner's workspace names where set, and answers the current ones.
	Label(ctx context.Context, set bool, workspaces []audit.Label) (current []audit.Label, saved bool, err error)
	// Lookup finds one retained diagnostic under the authority that authorize answers.
	Lookup(ctx context.Context, query audit.LookupQuery, authorize func(context.Context) string) (status, stage, reason string, err error)
	// Lost counts rows that never reached the log.
	Lost(audit.Counters)
	// Notice writes the notice of each interrupted command once.
	Notice(ctx context.Context) (recorded bool, err error)
	// Observe reads at most one process's end and appends it.
	Observe(ctx context.Context) (recorded string, err error)
	// Snapshot is one page of the retained log.
	Snapshot(ctx context.Context, writer, known, cursor string) (*audit.Page, error)
	// Stop writes the start of the core's own stop, Stopped its end.
	Stop(ctx context.Context) (recorded bool, err error)
	Stopped(ctx context.Context, confirmed bool) (recorded bool, err error)
}
