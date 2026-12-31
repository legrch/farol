package fence

import (
	"slices"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

// Entry is what one record file turned out to be.
type Entry uint8

const (
	// Gone: removed between the listing and the read, so lowered.
	Gone Entry = iota
	// Raised: a whole record of a phase.
	Raised
	// Unreadable: anything else. It fences and it is left where it is.
	Unreadable
)

// Admit says whether a Computer tool may run beside these entries. A shell
// marker outweighs everything: its command may still run.
// Otherwise the first record that is still there answers.
func Admit(entries []string, read func(string) Entry) error {
	if slices.ContainsFunc(entries, Marked) {
		return domain.ErrFenceUnread
	}
	for _, name := range entries {
		if !Recorded(name) {
			continue
		}
		switch read(name) {
		case Gone:
		case Raised:
			return domain.ErrFenceActive
		default:
			return domain.ErrFenceUnread
		}
	}
	return nil
}

// Stale reports whether a start that keeps these records removes this entry.
// The lock, the shell markers and their history are never removed.
func Stale(name string, keep map[string]Operation) bool {
	_, kept := keep[name]
	return !kept && name != Admission && !Marked(name) && !Preserved(name)
}

// Archive says what a fresh start does with one entry: move a marker to its
// history name, count history that is already there, or refuse what only looks
// like either.
func Archive(name string) (move, interrupted bool, err error) {
	switch {
	case Marked(name):
		return true, true, nil
	case Preserved(name):
		return false, true, nil
	case len(name) >= 6 && name[:6] == "shell-", len(name) >= 17 && name[:17] == "unresolved-shell-":
		return false, false, domain.ErrFenceShell
	}
	return false, false, nil
}
