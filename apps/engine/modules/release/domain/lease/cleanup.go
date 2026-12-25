package lease

import (
	"regexp"
	"slices"
)

// parentForm is the folder of one download. One that is being removed carries
// another name for the same extractions, so it is judged alike.
var parentForm = regexp.MustCompile(`^download-[0-9a-f]{32}(?:\.removing)?$`)

// Parent is whether a folder of that name in the update root holds extractions.
func Parent(name string) bool { return parentForm.MatchString(name) }

// Place is a folder and which one it was.
type Place struct {
	Path          string
	Device, Inode uint64
}

// Kept is an extraction that stays, and why.
type Kept struct {
	Entry string
	Cause Cause
}

// Fault is a failure of the disk, and what was looked at when it happened.
type Fault struct{ Entry, Error string }

// Report is what one cleanup did. Scanned names the folders it read to the end,
// so that a caller can tell a clear folder from one never seen; Root is nil when
// the update root itself could not be admitted.
type Report struct {
	Reclaimed []string
	Kept      []Kept
	Unscanned []string
	Scanned   []Place
	Root      *Place
	Faults    []Fault
	// Absent says that there is no update root, which is an empty cleanup.
	Absent bool
}

// Complete is whether every folder was read, nothing failed and no extraction is
// left. Anything else leaves the outcome unknown.
func (r Report) Complete() bool {
	return len(r.Kept) == 0 && len(r.Unscanned) == 0 && len(r.Faults) == 0
}

// Incomplete is whether the cleanup did not see all there was. Its report is then
// no proof that anything is absent.
func (r Report) Incomplete() bool {
	return len(r.Faults) > 0 || (len(r.Unscanned) > 0 && !r.Absent)
}

// Skip records a folder that was not read to the end.
func (r *Report) Skip(folder string) {
	if !slices.Contains(r.Unscanned, folder) {
		r.Unscanned = append(r.Unscanned, folder)
	}
}
