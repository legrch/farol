package client

import (
	"context"

	release "github.com/legrch/farol/apps/engine/modules/release/domain"
)

// HelperRecoveryObservation is the read-only part of the existing recovery
// runtime. A pre-ACK observer cannot obtain mutation, lock or journal authority
// by implementing this interface. Every method still requires physical custody.
type HelperRecoveryObservation interface {
	ReadPhase(context.Context) (string, error)
	Entries(context.Context) (HelperRecoveryEntries, error)
	MatchesTree(context.Context, HelperRecoveryEntry, release.HelperBuild) (bool, error)
	VerifyTree(context.Context, HelperRecoveryEntry, release.HelperBuild) error
}

// HelperRecoveryEntry names only existing fixed entries, never caller paths.
type HelperRecoveryEntry uint8

const (
	EntryApp HelperRecoveryEntry = iota
	EntryStaged
	EntryPrevious
	EntryFailed
	EntryRejectedTarget
)

type HelperRecoveryEntrySnapshot struct {
	Present, Directory, OwnedByEffectiveUser bool
	Identity                                 release.HelperIdentity
}

// HelperRecoveryEntries is one complete coherent nofollow observation of all
// five fixed names. Present=false proves absence, never an unreadable entry.
type HelperRecoveryEntries struct {
	App, Staged, Previous, Failed, RejectedTarget HelperRecoveryEntrySnapshot
}

// HelperRecoveryRuntime borrows real serialized route/lease/slot/admission
// custody for one immutable parsed request. The caller retains custody until
// actual native return, including cancellation. No method retries, cleans up,
// relaunches or substitutes a context/deadline. Unknown effects remain retained
// by the existing owner across calls and adapters; this is no second journal.
// Native methods independently enforce the original absolute budget, including
// an earlier context deadline even if context.Err's timer notification lags.
type HelperRecoveryRuntime interface {
	// ReadPhase validates the same operation journal and slot binding.
	ReadPhase(context.Context) (string, error)
	Entries(context.Context) (HelperRecoveryEntries, error)
	// MatchesTree returns false only for an original verification Refusal.
	// Internal, syscall, cleanup and cancellation failures remain errors.
	MatchesTree(context.Context, HelperRecoveryEntry, release.HelperBuild) (bool, error)
	// VerifyTree performs complete digest plus plist/build verification.
	VerifyTree(context.Context, HelperRecoveryEntry, release.HelperBuild) error
	Fence(context.Context) error
	Rename(context.Context, HelperRecoveryEntry, HelperRecoveryEntry, release.HelperIdentity) error
	Exchange(context.Context, HelperRecoveryEntry, HelperRecoveryEntry, release.HelperIdentity, release.HelperIdentity) error
	// WritePhase durably writes the same journal through its existing owner.
	WritePhase(context.Context, string) error
}
