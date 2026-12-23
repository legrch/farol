package fence

import "io"

// Launch is one command to start. The writers receive the command's output and
// must not block. Check is the last look at the owner's authority: it runs when
// the fence stands and the command is one step from running.
type Launch struct {
	Plan           Plan
	Input          []byte
	Stdout, Stderr io.Writer
	Check          func() error

	// extra reaches the supervisor and the stage in tests only; Run refuses it.
	extra []string
}
