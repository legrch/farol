package client

import "context"

// MemberJournal is what the calls of a connector need of the operations log
// that its process writes.
type MemberJournal interface {
	// Label is the name the owner gives a workspace now, or the last one known;
	// empty for a workspace without one.
	Label(ctx context.Context, workspaceID string) string
	// Flush has the log owner store every record of this process, and gives the
	// writer it is kept under and its counts as JSON. It is false where that is
	// not confirmed: no view that misses a record may prove anything.
	Flush(ctx context.Context) (writer string, diagnostics []byte, ok bool)
}
