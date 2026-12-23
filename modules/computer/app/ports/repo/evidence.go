package repo

import "context"

// Evidence writes a file the owner chose outside Farol's own folders.
type Evidence interface {
	// Replace puts content at target as a private file and answers the file's
	// name. A failure classified refused changed nothing at target; after any
	// other the file may or may not be there, and it is not written again.
	Replace(ctx context.Context, target string, content []byte) (string, error)
}
