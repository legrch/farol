package child

import "github.com/legrch/farol/pkg/profile"

// The three answers of Remaining.
const (
	remainingNone    = "none"
	remainingSome    = "some"
	remainingUnknown = "unknown"
)

// Remaining says whether a handed off task is unfinished, for what must not go on
// over one. look tells of the journal in the profile's Task child: whether such a
// task is there, whether any was ever handed off, and whether that is all there is
// to know. What is not all, or a child that cannot be named, is unknown only where
// serves says that this run turned the handoff on, or where a task was handed off
// before: elsewhere nothing tells that the handoff was ever used, and nothing is
// held back for it.
func Remaining(child Child, look func(profile.Root) (unfinished, ever, whole bool), serves func() bool) func() string {
	return func() string {
		var unfinished, ever, whole bool
		if !Missing(child) {
			if root, err := child.TaskRoot(); err == nil {
				unfinished, ever, whole = look(root)
			}
		}
		switch {
		case unfinished:
			return remainingSome
		case !whole && (ever || serves()):
			return remainingUnknown
		}
		return remainingNone
	}
}
