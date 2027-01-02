package capability

import (
	"context"

	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
)

// Lifetime is the one opening of a profile's task lifetime in an engine run, the
// scratch its clients work in and the one end of both.
type Lifetime interface {
	// Open answers the lifetime, opening it on the first call.
	Open() (Profile, error)
	// Scratch is the directory the clients of the lifetime work in.
	Scratch(context.Context) (repoport.Scratch, error)
	// Retire ends what was opened, asks join whether every call over it has
	// returned, and releases the scratch.
	Retire(ctx context.Context, join func(context.Context) bool) error
}
