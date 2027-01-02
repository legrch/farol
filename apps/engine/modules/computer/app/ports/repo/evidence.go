package repo

import "context"

type ReplaceFileParams struct {
	Target  string
	Content []byte
	Publish func() bool
}

// Evidence writes a file the owner chose outside Farol's own folders.
type Evidence interface {
	// ReplaceFile puts content at target as a private file and answers the file's
	// name. Publish is asked once, when only putting the file in place is left:
	// where it answers no, or ctx has ended by then, the target stays as it was
	// and nothing staged is left. A failure classified refused changed nothing
	// at target; after any other the file may or may not be there, and it is
	// not written again.
	ReplaceFile(context.Context, ReplaceFileParams) (string, error)
}
