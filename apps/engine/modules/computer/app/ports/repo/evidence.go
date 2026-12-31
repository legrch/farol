package repo

import "context"

// Evidence writes a file the owner chose outside Farol's own folders.
type Evidence interface {
	// Replace puts content at target as a private file and answers the file's
	// name. publish is asked once, when only putting the file in place is left:
	// where it answers no, or ctx has ended by then, the target stays as it was
	// and nothing staged is left. A failure classified refused changed nothing
	// at target; after any other the file may or may not be there, and it is
	// not written again.
	Replace(ctx context.Context, p ReplaceParams, publish func() bool) (string, error)
}

type ReplaceParams struct {
	Target  string
	Content []byte
}
