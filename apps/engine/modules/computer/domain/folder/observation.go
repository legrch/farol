package folder

import (
	"strings"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/snapshot"
)

// Binding identifies the first binding acknowledged during one verification.
// The verification itself can advance the generation again.
type Binding struct {
	WorkspaceID, CheckID           string
	RootIdentity                   authority.RootIdentity
	Generation, VerifiedGeneration uint64
}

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

// ValidCheck accepts the optional correlation ID of a folder check.
func ValidCheck(id, build string, root authority.RootIdentity) bool {
	return (id == "" || Identifier(id)) && Digest(build) && Measured(root)
}

// WithCheck binds an unbound folder on its first verification. Later checks
// retain that binding even when the device has been renumbered.
func WithCheck(w snapshot.Workspace, check snapshot.AccessCheck) snapshot.Workspace {
	if w.RootIdentity == nil {
		w.RootIdentity = new(check.RootIdentity)
	} else {
		check.RootIdentity = *w.RootIdentity
	}
	w.AccessCheck = &check
	return w
}

// Checked requires an explicit check for this build, generation and binding.
func Checked(w snapshot.Workspace, generation uint64, build string) bool {
	c := w.AccessCheck
	return c != nil && c.ComputerGeneration == generation && c.BuildID == build &&
		w.RootIdentity != nil && c.RootIdentity == *w.RootIdentity
}

// SameLayout is the exact Git layout an unattended check may confirm.
func SameLayout(a, b *authority.GitMetadata) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}

// Primary reports a checkout whose Git history stays inside its root.
func Primary(root string, git *authority.GitMetadata) bool {
	inside := strings.TrimSuffix(root, "/") + "/.git"
	return git != nil && git.GitDirectory == inside && git.CommonDirectory == inside
}

// Verification is what one verification of a folder records about how it was
// made.
type Verification struct {
	Profile, Protocol, RuntimeGeneration string
}

// VerificationOf names one, false for values the document cannot carry. An empty
// runtime is an offline one.
func VerificationOf(access authority.Access, runtime, build, checkID string, root authority.RootIdentity,
	git *authority.GitMetadata) (Verification, bool) {
	if runtime == "" {
		runtime = "runtime-offline"
	}
	runtime += ":" + build
	if !ValidCheck(checkID, build, root) || len(runtime) > 160 || !canonical(git) {
		return Verification{}, false
	}
	protocol := "readonly-workspace/1"
	if access == authority.WriteAccess {
		protocol = "mutable-workspace/1"
	}
	return Verification{Profile: "computer.local." + string(access) + "/1", Protocol: protocol, RuntimeGeneration: runtime}, true
}

func canonical(found *authority.GitMetadata) bool {
	return found == nil || authority.CanonicalPath(found.GitDirectory) && authority.CanonicalPath(found.CommonDirectory)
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

// Written is what a completed edit wrote.
type Written struct {
	RelativePath, Operation string
	Bytes                   uint64
	Replacements            uint32
	BeforeSHA256            *string
	AfterSHA256             string
}
