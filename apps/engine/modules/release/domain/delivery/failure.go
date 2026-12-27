package delivery

import (
	"strings"

	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
)

// Code is why a step did not succeed, in the words of the update records and of
// the window.
type Code string

// The codes that no request, download or package has of its own.
const (
	CandidateMissing      Code = "UPDATE_CANDIDATE_MISSING"
	Cancelled             Code = "UPDATE_DOWNLOAD_CANCELLED"
	ProducerUnidentified  Code = "UPDATE_PRODUCER_IDENTITY_UNCONFIRMED"
	ProducerUnconfirmed   Code = "UPDATE_DOWNLOAD_PRODUCER_UNCONFIRMED"
	ExtractionUnconfirmed Code = "UPDATE_DOWNLOAD_EXTRACTION_UNCONFIRMED"
	FolderChanged         Code = "UPDATE_DOWNLOAD_STAGE_CHANGED"
	FolderDisplaced       Code = "UPDATE_DOWNLOAD_STAGE_DISPLACED"
	StagingUnknown        Code = "UPDATE_STAGING_OUTCOME_UNKNOWN"
	ReadyUnknown          Code = "UPDATE_READY_COMMIT_UNKNOWN"
	ReadyFailed           Code = "UPDATE_READY_PERSIST_FAILED"
	NoRoom                Code = "UPDATE_DISK_FULL"
	FolderUnavailable     Code = "UPDATE_STAGE_UNAVAILABLE"
	PackageRefused        Code = "UPDATE_PACKAGE_MISMATCH"
)

// The codes of an update from outside the application, in the words that its
// maintainers know.
const (
	ArgumentsInvalid        Code = "UPDATE_SUPERVISOR_ARGUMENTS_INVALID"
	InputUnsafe             Code = "UPDATE_SUPERVISOR_INPUT_UNSAFE"
	InputChanged            Code = "UPDATE_SUPERVISOR_INPUT_CHANGED"
	ReplaceReadyUnsupported Code = "UPDATE_REPLACE_READY_UNSUPPORTED"
	ManifestInvalid         Code = "UPDATE_MANIFEST_INVALID"
	IdentitiesInvalid       Code = "UPDATE_SELECTED_IDENTITIES_INVALID"
	ResourceOverlap         Code = "UPDATE_RESOURCE_OVERLAP"
	ResourcesInvalid        Code = "UPDATE_RESOURCES_INVALID"
	ResourcesChanged        Code = "UPDATE_RESOURCES_CHANGED"
	RecoveryParentUnsafe    Code = "UPDATE_RECOVERY_PARENT_UNSAFE"
	ArchiveUnsafe           Code = "UPDATE_ARCHIVE_UNSAFE"
	ArchiveChanged          Code = "UPDATE_ARCHIVE_CHANGED"
	SourceChanged           Code = "UPDATE_SOURCE_CHANGED"
	SlotAmbiguous           Code = "UPDATE_INSTALLED_SLOT_AMBIGUOUS"
	PromotionBusy           Code = "UPDATE_PROMOTION_BUSY"
	ProfileBusy             Code = "UPDATE_PROFILE_BUSY"
	ProfileUnsafe           Code = "UPDATE_PREDECESSOR_ROOT_UNSAFE"
	ProfileChanged          Code = "UPDATE_PREDECESSOR_ROOT_CHANGED"
	OperationPending        Code = "UPDATE_EXISTING_OPERATION_REQUIRES_REVIEW"
	WorkPending             Code = "PROMOTION_DRAIN_REQUIRED"
	WorkUnreadable          Code = "PROMOTION_STATE_UNREADABLE"
	DesktopUnconfirmed      Code = "UPDATE_PREDECESSOR_LIFETIME_UNCONFIRMED"
	DesktopChanged          Code = "UPDATE_PREDECESSOR_LIFETIME_CHANGED"
	ExitUnconfirmed         Code = "UPDATE_PREDECESSOR_EXIT_UNCONFIRMED"
	ClosureUnconfirmed      Code = "UPDATE_PREDECESSOR_CLOSURE_UNCONFIRMED"
	QuitUnconfirmed         Code = "UPDATE_PREDECESSOR_QUIT_UNCONFIRMED"
	PreflightExpired        Code = "UPDATE_PREFLIGHT_EXPIRED"
	CompletionUnconfirmed   Code = "UPDATE_HELPER_COMPLETION_UNCONFIRMED"
	SupervisorFailed        Code = "UPDATE_SUPERVISOR_FAILED"
)

// Failure is a step that did not succeed. Reason is the diagnostic word of a
// request, a download or a package. Unknown says that what is on disk was not
// established: only a later start may look at it again.
type Failure struct {
	Code    Code
	Reason  string
	RetryAt int64
	Unknown bool
}

func (f *Failure) Error() string { return string(f.Code) }

// Refuse is a known failure.
func Refuse(code Code) *Failure { return &Failure{Code: code} }

// Uncertain is a failure that leaves the disk unknown.
func Uncertain(code Code) *Failure { return &Failure{Code: code, Unknown: true} }

// CodeOf is the code of a refused request, download or package.
func CodeOf(refusal selection.Refusal) Code {
	return Code("UPDATE_" + strings.ToUpper(string(refusal)))
}
