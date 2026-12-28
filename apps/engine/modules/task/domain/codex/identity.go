// Package codex holds Task's facts and rules about the local Codex: which files
// may be looked at, what identifies one, which one is offered and what is
// observed of it. A file that cannot be proven is refused; nothing here runs one.
package codex

// MaximumBytes is the largest file that is read to be offered.
const MaximumBytes = 512 << 20

// Refusal is the closed reason a file is not offered. Empty refuses nothing.
type Refusal string

const (
	NotRegular  Refusal = "not-a-regular-file"
	Writable    Refusal = "world-or-group-writable"
	WrongOwner  Refusal = "wrong-owner"
	Oversize    Refusal = "oversize"
	Changed     Refusal = "changed-during-discovery"
	SymlinkLoop Refusal = "symlink-loop"
	Unreadable  Refusal = "unreadable"
)

// Facts are what the opened file says about itself before it is read.
type Facts struct {
	Regular     bool
	Owner       uint32
	Effective   uint32
	Permissions uint32
	Size        int64
}

// Admit refuses a file that another account may have written, or that is not a
// file of a bounded size.
func Admit(f Facts) Refusal {
	switch {
	case !f.Regular:
		return NotRegular
	case f.Owner != f.Effective && f.Owner != 0:
		return WrongOwner
	case f.Permissions&0o022 != 0:
		return Writable
	case f.Size < 1 || f.Size > MaximumBytes:
		return Oversize
	}
	return ""
}

// Identity is one file as it was read. Two readings of an unchanged file are
// equal in every field.
type Identity struct {
	Device   uint64
	Inode    uint64
	Size     int64
	Modified int64
	Status   int64
	Digest   string
}

// Identified is one reading: the identity, or why there is none. Measured says
// that Identity.Size is known although the file was refused.
type Identified struct {
	Identity Identity
	Refusal  Refusal
	Measured bool
}
