// Package settled holds the rules of how an update ended, asked once at a
// start of Farol: what the records of a restart say together with the build that
// is installed and the one that runs, and what may be concluded from them. The
// phase of a journal is evidence, never a reason to do a step again.
package settled

import (
	"errors"
	"regexp"
	"slices"
	"strings"

	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/download"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
)

// The phases a settlement ends in.
const (
	Completed  = "completed"
	RolledBack = "rolled_back"
)

// The codes that only a settlement has.
const (
	// Unavailable is a start that could not read what it needs.
	Unavailable         delivery.Code = "UPDATE_RECOVERY_UNAVAILABLE"
	RecordInvalid       delivery.Code = "UPDATE_RECORD_INVALID"
	JournalInvalid      delivery.Code = "UPDATE_OPERATION_JOURNAL_INVALID"
	OperationMismatch   delivery.Code = "UPDATE_OPERATION_IDENTITY_MISMATCH"
	IdentityMismatch    delivery.Code = "UPDATE_RECOVERY_IDENTITY_MISMATCH"
	RestoreUnknown      delivery.Code = "UPDATE_RESTORE_OUTCOME_UNKNOWN"
	BindingUnconfirmed  delivery.Code = "UPDATE_SLOT_BINDING_UNCONFIRMED"
	PreparationUnknown  delivery.Code = "UPDATE_PREPARATION_UNRECONCILED"
	HelperUnconfirmed   delivery.Code = "UPDATE_HELPER_EXIT_UNCONFIRMED"
	ArchiveUnconfirmed  delivery.Code = "UPDATE_ARCHIVE_CLEANUP_UNCONFIRMED"
	AcceptedUnconfirmed delivery.Code = "UPDATE_ACCEPTED_SOURCE_UNCONFIRMED"
	SourceUnconfirmed   delivery.Code = "UPDATE_SOURCE_IDENTITY_UNCONFIRMED"
	VerificationBlocked delivery.Code = "UPDATE_VERIFICATION_RECOVERY_REQUIRED"
	PackageInvalid      delivery.Code = "UPDATE_RETAINED_PACKAGE_INVALID"
	// HelperNotStarted holds a ready update whose restart did not begin.
	HelperNotStarted delivery.Code = "UPDATE_HELPER_NOT_STARTED"
	// HelperRefused says that the helper left before it changed anything.
	HelperRefused delivery.Code = "UPDATE_HELPER_REFUSED"
	// HandoffUnknown and QuitUnknown keep the operation: a helper may be at work.
	HandoffUnknown delivery.Code = "UPDATE_HANDOFF_UNKNOWN"
	QuitUnknown    delivery.Code = "UPDATE_QUIT_OUTCOME_UNKNOWN"
)

// NotStarted is what the refusal of a helper that never began says.
const NotStarted = "helper_not_started"

// Kept is the record of an update that is ready, from the offer to its end.
// Manifest is the exact JSON of it. Released is nil in a record that does not say
// whether the archive was given up; GivenUp says that this start did it.
type Kept struct {
	Handle                 string
	Manifest               []byte
	Notes                  *string
	Operation, Preparation *release.Operation
	// Staged identifies the verified bundle across a rename, including a refused launch.
	Staged   *delivery.Identity
	ID       string
	Released *bool
	GivenUp  bool
	// Named is whether the record says anything of a helper, Helper what.
	Named  bool
	Helper *release.Helper
}

// Record is a record as it lies on the disk: the digest of its exact content, and
// when it was written, in milliseconds.
type Record struct {
	Digest  string
	Written int64
}

// ArchiveGone is whether the archive holds no bytes any more.
func (k Kept) ArchiveGone() bool { return k.GivenUp || k.Released != nil && *k.Released }

// Plain is whether the record is only an offer: no restart began with it, and its
// whole archive is in the folder of the download it names.
func (k Kept) Plain(root string) bool {
	file, inside := strings.CutPrefix(k.Handle, root+"/"+delivery.FolderPrefix+k.ID+"/github-updates/")
	return k.Operation == nil && k.Preparation == nil && k.Helper == nil && !k.ArchiveGone() && k.ID != "" &&
		inside && file != "" && !strings.Contains(file, "/")
}

// Saved is the record as the rules of a selection read it.
func (k Kept) Saved() selection.Saved {
	target := func(op *release.Operation) *selection.Target {
		if op == nil {
			return nil
		}
		return &selection.Target{Digest: op.Target.Digest, Version: op.Target.Version, BuildID: op.Target.BuildID}
	}
	return selection.Saved{
		Handle: k.Handle, Manifest: k.Manifest, Operation: target(k.Operation), Preparation: target(k.Preparation),
		Helper: k.Helper != nil, Released: k.ArchiveGone(),
	}
}

// Receipt is what a settled update leaves: its record, how it ended and which
// build saw it end.
type Receipt struct {
	Kept
	Phase, Running string
}

// Restore is the record of a way back to an earlier version, which Farol up to
// 0.5.34 could begin. Helper is nil when no process was named.
type Restore struct {
	// Digest names the exact persisted bytes, including older encodings.
	Digest                        string
	Action                        string
	Operation                     release.Operation
	Prior                         string
	NotStartedAt, InstalledBefore *release.Build
	Named                         bool
	Helper                        *release.Helper
}

// Marker is the record that a package may still be unpacked. Formed is false for
// one that no Farol wrote; Raw is its exact content.
type Marker struct {
	Raw                   []byte
	Formed                bool
	Handle, OperationRoot string
}

var operationForm = regexp.MustCompile(`^[0-9a-f]{32}$`)

// Copy is the operation whose copy must be gone before the marker may go; empty
// when it names none. ok is false for a marker that names nothing of this root.
func (m Marker) Copy(root string) (id string, ok bool) {
	handle, inside := strings.CutPrefix(m.Handle, root+"/")
	for part := range strings.SplitSeq(handle, "/") {
		inside = inside && part != "" && part != "." && part != ".."
	}
	if !m.Formed || !inside {
		return "", false
	}
	if m.OperationRoot == "" {
		return "", true
	}
	id, inside = strings.CutPrefix(m.OperationRoot, root+"/")
	return id, inside && operationForm.MatchString(id)
}

// Unverified is why a kept package is not offered. A disk without room and a
// check that is in the way say nothing against the package.
func Unverified(err error) error {
	code := PackageInvalid
	var failure *delivery.Failure
	switch {
	case !errors.As(err, &failure) || failure == nil || failure.Unknown:
		code = delivery.StagingUnknown
	case failure.Reason == string(download.ReasonCapacity):
		code = VerificationBlocked
	case failure.Reason == string(download.ReasonDisk):
		code = delivery.NoRoom
	}
	return delivery.Uncertain(code)
}

// Runs is whether the build that runs is that one.
func Runs(running selection.Running, build release.Build) bool {
	return running.BuildID == build.BuildID && running.Version == build.Version
}

// Settled is how an operation ended whose helper is no more: by the build that is
// installed, and only while that very build runs. Empty says that it cannot be
// told. installed is nil for a build that is neither side.
func Settled(op release.Operation, installed *release.Build, running selection.Running) string {
	switch {
	case installed == nil || !Runs(running, *installed):
		return ""
	case *installed == op.Target:
		return Completed
	case *installed == op.Source:
		return RolledBack
	}
	return ""
}

// Conflicts is whether the record of a download is not that of the ready update.
func Conflicts(intent delivery.Intent, kept Kept, m selection.Manifest) bool {
	id := ""
	if intent.Folder != nil {
		id = intent.Folder.ID
	}
	return kept.Operation != nil || intent.BuildID != m.BuildID || intent.ArchiveSHA256 != m.ArchiveSha256 || id != kept.ID
}

// Replaces is whether a download was to replace this offer and has not: the offer
// is plain and came of another download. It then says nothing of this one, which
// ends as if there were no offer.
func Replaces(intent delivery.Intent, kept Kept, root string) bool {
	return intent.Folder != nil && intent.Folder.ID != kept.ID && kept.Plain(root)
}

// ended is the build a settled receipt says was left installed.
func (r Receipt) ended() *release.Build {
	switch {
	case r.Operation == nil:
		return nil
	case r.Phase == Completed:
		return &r.Operation.Target
	case r.Phase == RolledBack:
		return &r.Operation.Source
	}
	return nil
}

func later(left, right string) bool {
	order, ok := selection.Compare(left, right)
	return ok && order > 0
}

// Superseded is whether a later build than the receipt knows runs, installed some
// other way. Nothing of the receipt is then left to settle.
func (r Receipt) Superseded(running selection.Running) bool {
	left := r.ended()
	return left != nil && r.Running == left.BuildID &&
		running.BuildID != r.Operation.Target.BuildID && later(running.Version, r.Operation.Target.Version)
}

// Precedes is whether the receipt is that of the update before this operation: it
// left the build this one began with, or one that was replaced by hand between.
func (r Receipt) Precedes(next release.Operation) bool {
	if r.Operation == nil || r.Operation.ID == next.ID {
		return false
	}
	left := r.ended()
	return r.Running == next.Source.BuildID && slices.Contains([]release.Build{r.Operation.Source, r.Operation.Target}, next.Source) ||
		left != nil && r.Running == left.BuildID && later(next.Source.Version, r.Operation.Target.Version)
}

// Removal distinguishes a live refusal from recovery after an earlier start.
type Removal uint8

const (
	AtStartup Removal = iota
	BeforeDispatch
	AfterRefusal
)

// Allows says whether this owner may remove a copy with these neighbors.
func (how Removal) Allows(entries []string) bool {
	switch how {
	case BeforeDispatch:
		return Untouched(entries)
	case AtStartup, AfterRefusal:
		return Removable(entries)
	default:
		return false
	}
}

// Untouched is whether a folder holds only what a restart makes before its helper
// works. The helper writes its log first and its journal behind it.
func Untouched(entries []string) bool {
	return !slices.ContainsFunc(entries, func(name string) bool { return name != Binding && name != Copy })
}

// Removable is whether a folder holds only what may be there while a copy is made.
func Removable(entries []string) bool {
	return !slices.ContainsFunc(entries, func(name string) bool { return name != Binding && name != Copy && name != Log })
}

// The names in the folder of an operation.
const (
	Binding = "slot-binding.json"
	Copy    = "staged.app"
	Log     = "helper.log.jsonl"
)

// clockStep is by how much the clock may have been set between a record and the
// start of the Mac. Both are instants, so no zone comes into it.
const clockStep = 10 * 60_000

// Undispatched is whether nothing can have come of an operation whose helper has
// no name: what started it was over before the Mac last started. Such a helper did
// nothing, whether it ran or not: its request is sent only once its process id is on
// the disk.
func Undispatched(kept Kept, written, boot int64) bool {
	return kept.Helper == nil && boot-written > clockStep
}
