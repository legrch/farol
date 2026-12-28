package update

import (
	"slices"
	"strings"
)

// recheckable refusals precede admission or any helper: they launched nothing,
// so an explicit check may clear them and the timer may try again.
var recheckable = []string{
	"UPDATE_CONNECTOR_ACTIVE",
	"UPDATE_TASK_ROUTE_NEEDS_DRAIN",
	"UPDATE_BROWSER_OPEN",
	"UPDATE_BROWSER_BUSY",
	"UPDATE_BROWSER_DRAFT",
	"UPDATE_WORK_PENDING",
	"UPDATE_RESTORE_NOT_READY",
}

// confirmedOnly refusals are passed by the owner's confirmation or the timer,
// never cleared by a check.
var confirmedOnly = []string{"UPDATE_BROWSER_STATE_UNKNOWN"}

// unresolvedStages are recovery codes that keep an interrupted download's files.
// They are unresolved although their spelling has no UNKNOWN.
var unresolvedStages = []string{
	"UPDATE_DOWNLOAD_EXTRACTION_UNCONFIRMED",
	"UPDATE_DOWNLOAD_STAGE_CHANGED",
	"UPDATE_DOWNLOAD_STAGE_DISPLACED",
}

// Recheckable reports whether an explicit check may clear the block.
func Recheckable(code string) bool { return slices.Contains(recheckable, code) }

// codes are the failure codes an answer may carry, beside the recheckable
// restart refusals. tests/fixtures/release-update-codes.json
// holds the same list and says where each comes from. An admitted code is a word
// the desktop may refuse with; it says nothing about recovery, which the rules
// decide.
var codes = []string{
	// The desktop's production ports.
	"UPDATE_ACCEPTED_SOURCE_UNCONFIRMED",
	"UPDATE_ADOPTION_BUILD_INELIGIBLE",
	"UPDATE_ADOPTION_CHECKSUM_MISMATCH",
	"UPDATE_ADOPTION_INTERRUPTED",
	"UPDATE_ADOPTION_INVALID_INSTALLED_VERSION",
	"UPDATE_ADOPTION_INVALID_MANIFEST",
	"UPDATE_ADOPTION_INVALID_RELEASE_METADATA",
	"UPDATE_ADOPTION_MISSING_ASSET",
	"UPDATE_ADOPTION_NETWORK_FAILURE",
	"UPDATE_ADOPTION_OVERSIZE",
	"UPDATE_ADOPTION_PACKAGE_MISMATCH",
	"UPDATE_ADOPTION_RATE_LIMITED",
	"UPDATE_ADOPTION_RECORD_UNWRITTEN",
	"UPDATE_ADOPTION_RELEASE_CATALOGUE_INCOMPLETE",
	"UPDATE_ADOPTION_RELEASE_MISMATCH",
	"UPDATE_ADOPTION_RELEASE_NOT_FOUND",
	"UPDATE_ADOPTION_RELEASE_WITHDRAWN",
	"UPDATE_ADOPTION_TREE_MISMATCH",
	"UPDATE_ADOPTION_TREE_UNREADABLE",
	"UPDATE_ADOPTION_WRONG_PROVENANCE",
	"UPDATE_ARCHIVE_CLEANUP_UNCONFIRMED",
	"UPDATE_AUTOMATIC_PREFERENCE_FENCE_UNCONFIRMED",
	"UPDATE_AUTOMATIC_PREFERENCE_INVALID",
	"UPDATE_AUTOMATIC_PREFERENCE_OUTCOME_UNKNOWN",
	"UPDATE_AUTOMATIC_PREFERENCE_SCOPE_REQUIRED",
	"UPDATE_AUTOMATIC_PREFERENCE_UNREADABLE",
	"UPDATE_BROWSER_RELEASE_UNCONFIRMED",
	"UPDATE_BROWSER_STATE_UNKNOWN",
	"UPDATE_CANDIDATE_CHANGED",
	"UPDATE_CANDIDATE_MISSING",
	"UPDATE_CHECKSUM_MISMATCH",
	"UPDATE_CONFIRMATION_STALE",
	"UPDATE_DISK_FULL",
	"UPDATE_DOWNLOAD_CANCELLED",
	"UPDATE_DOWNLOAD_EXTRACTION_UNCONFIRMED",
	"UPDATE_DOWNLOAD_INTERRUPTED",
	"UPDATE_DOWNLOAD_STAGE_CHANGED",
	"UPDATE_DOWNLOAD_STAGE_DISPLACED",
	"UPDATE_DOWNLOAD_TIMED_OUT",
	"UPDATE_HANDOFF_UNKNOWN",
	"UPDATE_HANDOFF_UNRECONCILED",
	"UPDATE_HELPER_EXIT_UNCONFIRMED",
	"UPDATE_HELPER_GO_CORE_REQUIRED",
	"UPDATE_HELPER_REFUSED",
	"UPDATE_INTERRUPTED",
	"UPDATE_INVALID_INSTALLED_VERSION",
	"UPDATE_INVALID_MANIFEST",
	"UPDATE_INVALID_RELEASE_METADATA",
	"UPDATE_LOCAL_MANIFEST_INVALID",
	"UPDATE_LOCAL_VERSION_MISMATCH",
	"UPDATE_MISSING_ASSET",
	"UPDATE_NETWORK_FAILURE",
	"UPDATE_NOTICE_CHANGED",
	"UPDATE_NOTICE_OUTCOME_UNKNOWN",
	"UPDATE_OPERATION_IDENTITY_MISMATCH",
	"UPDATE_OPERATION_JOURNAL_INVALID",
	"UPDATE_ORIGINAL_READY_CHANGED",
	"UPDATE_OVERSIZE",
	"UPDATE_PACKAGE_MISMATCH",
	"UPDATE_PACKAGE_NOT_READY",
	"UPDATE_PREFERENCES_UNREADABLE",
	"UPDATE_PREPARATION_UNRECONCILED",
	"UPDATE_PREPARE_FAILED",
	"UPDATE_PRODUCER_IDENTITY_UNCONFIRMED",
	"UPDATE_QUIT_ADMISSION_UNKNOWN",
	"UPDATE_QUIT_DEADLINE_EXPIRED",
	"UPDATE_QUIT_OUTCOME_UNKNOWN",
	"UPDATE_QUIT_PREFERENCE_FENCE_UNCONFIRMED",
	"UPDATE_QUIT_PREFERENCE_INVALID",
	"UPDATE_QUIT_PREFERENCE_OUTCOME_UNKNOWN",
	"UPDATE_QUIT_PREFERENCE_UNREADABLE",
	"UPDATE_RATE_LIMITED",
	"UPDATE_READY_COMMIT_UNKNOWN",
	"UPDATE_READY_PERSIST_FAILED",
	"UPDATE_RECORD_INVALID",
	"UPDATE_RECOVERY_IDENTITY_MISMATCH",
	"UPDATE_RECOVERY_UNAVAILABLE",
	"UPDATE_RELEASE_CATALOGUE_INCOMPLETE",
	"UPDATE_RELEASE_FORMAT_NEWER",
	"UPDATE_RELEASE_MISMATCH",
	"UPDATE_RELEASE_NOT_FOUND",
	"UPDATE_RELEASE_WITHDRAWN",
	"UPDATE_RESTORE_OUTCOME_UNKNOWN",
	"UPDATE_RETAINED_MANIFEST_INVALID",
	"UPDATE_RETAINED_PACKAGE_INVALID",
	"UPDATE_RETAINED_VERSION_MISMATCH",
	"UPDATE_ROLLED_BACK",
	"UPDATE_SLOT_BINDING_UNCONFIRMED",
	"UPDATE_SOURCE_IDENTITY_MISMATCH",
	"UPDATE_SOURCE_IDENTITY_UNCONFIRMED",
	"UPDATE_STAGE_UNAVAILABLE",
	"UPDATE_STAGING_OUTCOME_UNKNOWN",
	"UPDATE_STATE_UNREADABLE",
	"UPDATE_SUPERVISOR_ALREADY_USED",
	"UPDATE_SUPERVISOR_UNCONFIRMED",
	"UPDATE_VERIFICATION_RECOVERY_REQUIRED",
	"UPDATE_WORK_DRAIN_UNCONFIRMED",
	"UPDATE_WRONG_PROVENANCE",
	// What the desktop's driver says for an acknowledgment that does not match.
	"UPDATE_QUIT_PREFERENCE_ACK_MISMATCH",
	// What the engine says itself: that nobody would keep the installer helper, and
	// that the helper did not start. The desktop only passes it on.
	"UPDATE_HELPER_LIFETIME_UNAVAILABLE",
	"UPDATE_HELPER_NOT_STARTED",
	// The rules' own unresolved view codes, which a notice gives back as blocked.
	"UPDATE_LATER_OUTCOME_UNKNOWN",
	"UPDATE_LOCAL_IMPORT_UNKNOWN",
	"UPDATE_SKIP_OUTCOME_UNKNOWN",
	// Only the ports of the scenario table give these.
	"TASK_OUTCOME_UNKNOWN",
	"UPDATE_ADMISSION_UNKNOWN",
	"UPDATE_DISCOVERY_OUTCOME_UNKNOWN",
	"UPDATE_OFFLINE",
	"UPDATE_RECEIPT_INVALID",
	"UPDATE_STAGING_FAILED",
	"UPDATE_UNCLASSIFIED",
	"UPDATE_WRITE_REFUSED",
}

// Refusable reports whether an answer may refuse with this code: it is one of the
// closed list.
func Refusable(code string) bool { return Recheckable(code) || slices.Contains(codes, code) }

// Unresolved is the one test of "the outcome of this update code is unknown".
func Unresolved(code string) bool {
	return strings.Contains(code, "UNKNOWN") || slices.Contains(unresolvedStages, code)
}

// retryable reports a block that precedes installer dispatch, which a restart
// passes with confirmation and the timer passes without.
func retryable(blockedBy string) bool {
	return Recheckable(blockedBy) || slices.Contains(confirmedOnly, blockedBy)
}

// helperNotStarted is a restart whose helper certainly did nothing.
const helperNotStarted = "UPDATE_HELPER_NOT_STARTED"

// confirmable reports a block that the owner's confirmation passes. The timer does
// not repeat a helper that did not start: whatever kept it is likely still there.
func confirmable(blockedBy string) bool { return retryable(blockedBy) || blockedBy == helperNotStarted }

// wellFormed is the closed spelling of a code taken from a port.
func wellFormed(code string) bool {
	if code == "" || len(code) > 101 || code[0] < 'A' || code[0] > 'Z' {
		return false
	}
	return strings.Trim(code, "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_") == ""
}

// fenced is whether a refusal requires recovery: it says so, or its own code
// leaves the outcome unknown, which no flag lifts.
func fenced(refusal Refused) bool {
	return refusal.Recovery == Required || Unresolved(refusal.Code)
}

// fencedUnlessCleared is fenced for the ports whose silence means recovery.
func fencedUnlessCleared(refusal Refused) bool {
	return refusal.Recovery != NotRequired || Unresolved(refusal.Code)
}

func failedView(code string, recoveryRequired bool) View {
	return View{Phase: Failed, Code: code, RecoveryRequired: recoveryRequired}
}
