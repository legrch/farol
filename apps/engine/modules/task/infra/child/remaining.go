package child

import (
	"sync/atomic"

	"github.com/legrch/farol/pkg/profile"
)

// The three answers of Remaining.
const (
	remainingNone    = "none"
	remainingSome    = "some"
	remainingUnknown = "unknown"
)

// Seen remembers for one run that a look showed a task that was handed off, so that
// a journal that cannot be read later does not read as one that never had any. All
// who ask share it.
type Seen struct{ handed atomic.Bool }

// Remaining says whether a handed off task is unfinished, for what must not go on
// over one. look tells of the journal in the profile's Task child: whether such a
// task is there, whether any was ever handed off, and whether that is all there is
// to know. What is not all, or a child that cannot be named, is unknown only where
// serves says that this run turned the handoff on, or where a task was handed off
// before, by this look or an earlier one of the run: elsewhere nothing tells that the handoff was ever used, and nothing is
// held back for it.
func Remaining(child Child, look func(profile.Root) (unfinished, ever, whole bool), serves func() bool, seen *Seen) func() string {
	return func() string {
		var unfinished, ever, whole bool
		if !Missing(child) {
			if root, err := child.TaskRoot(); err == nil {
				unfinished, ever, whole = look(root)
			}
		}
		if unfinished || ever {
			seen.handed.Store(true)
		}
		switch {
		case unfinished:
			return remainingSome
		case !whole && (seen.handed.Load() || serves()):
			return remainingUnknown
		}
		return remainingNone
	}
}
