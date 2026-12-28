package folder

import "github.com/legrch/farol/apps/engine/modules/computer/domain/authority"

// Drift is how a saved folder compares with the directory now at its path. It
// is an observation: folders are bound by path, so it never rebinds, refuses or
// withdraws by itself.
type Drift string

const (
	Same       Drift = "same"
	Renumbered Drift = "device-renumbered"
	Different  Drift = "different-object"
	Unmeasured Drift = "unmeasured"
)

// Classify compares the saved identity with the measured one; nil is a folder
// saved without identity, or no directory now.
func Classify(bound, measured *authority.RootIdentity) Drift {
	switch {
	case bound == nil || measured == nil:
		return Unmeasured
	case bound.Inode != measured.Inode:
		return Different
	case bound.Device != measured.Device:
		return Renumbered
	}
	return Same
}

// Match is one matching line.
type Match struct {
	Path      string
	Line      uint64
	Text      string
	Truncated bool
}

// Unshown counts, by kind, what a listing or a search met and did not carry, so
// that a caller does not take it for absent. What the file policy or the owner's
// exclusions deny is never counted.
type Unshown struct {
	Links, HardLinks, Special, Unnamed uint32
	// A search's own: files over the size it reads or that are not text, and that
	// it stopped at its time or byte budget before every file.
	TooLarge, NotText uint32
	StoppedEarly      bool
}

// VerificationInspected is what the inspection answered for exactly that
// request.
type VerificationInspected struct {
	WorkspaceID string
	CallID      string
}

// Written is what a completed edit wrote.
type Written struct {
	RelativePath, Operation string
	Bytes                   uint64
	Replacements            uint32
	BeforeSHA256            *string
	AfterSHA256             string
}
