package client

import "context"

// CodexFiles looks at where the names of Codex files lead, and opens none. A volume
// may hang, so ctx bounds each look: one that did not end says nothing.
type CodexFiles interface {
	// Missing reports that there is no file at path. Any other failure to look says
	// nothing.
	Missing(ctx context.Context, path string) bool
	// Canonical is the file that path leads to, empty where that is not known.
	Canonical(ctx context.Context, path string) string
}
