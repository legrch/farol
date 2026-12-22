package publication

import (
	"cmp"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// Selection is the Task selection one Computer publication carries: the Codex
// authority of type S and the optional read pair. The publication owner keeps it
// opaque, and it is never mutated after Publish. The Computer active bit and the
// journal and publication revisions are not its identity.
type Selection[S any] struct {
	Codex *S
	Read  *wire.TaskCodexReadSelection
}

// Carried is the selection held in what a publication record carries, empty
// without one.
func Carried[S any](carried any) Selection[S] {
	selection, _ := carried.(*Selection[S])
	return *cmp.Or(selection, &Selection[S]{})
}
