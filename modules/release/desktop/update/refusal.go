package update

import (
	"slices"

	rules "github.com/legrch/farol/modules/release/domain/update"
)

// codes are the failure codes the desktop's updater ports give, as the scenario
// table tests/fixtures/release-updater-cases.json records them, beside the
// recheckable restart refusals the rules own. An admitted code is a word the
// desktop may refuse with; it says nothing about recovery, which the rules
// decide.
var codes = []string{
	// Restart, restore and apply on Quit.
	"TASK_OUTCOME_UNKNOWN",
	"UPDATE_ADMISSION_UNKNOWN",
	"UPDATE_BROWSER_RELEASE_UNCONFIRMED",
	"UPDATE_BROWSER_STATE_UNKNOWN",
	"UPDATE_HANDOFF_UNKNOWN",
	"UPDATE_HANDOFF_UNRECONCILED",
	"UPDATE_RESTORE_OUTCOME_UNKNOWN",
	"UPDATE_UNCLASSIFIED",
	"UPDATE_WORK_DRAIN_UNCONFIRMED",
	// Recovery, discovery, staging, retention and the choice of a build.
	"UPDATE_CANDIDATE_CHANGED",
	"UPDATE_CHECKSUM_MISMATCH",
	"UPDATE_DISCOVERY_OUTCOME_UNKNOWN",
	"UPDATE_DOWNLOAD_EXTRACTION_UNCONFIRMED",
	"UPDATE_DOWNLOAD_INTERRUPTED",
	"UPDATE_DOWNLOAD_STAGE_CHANGED",
	"UPDATE_DOWNLOAD_STAGE_DISPLACED",
	"UPDATE_LOCAL_MANIFEST_INVALID",
	"UPDATE_OFFLINE",
	"UPDATE_OUTCOME_UNKNOWN",
	"UPDATE_READY_COMMIT_UNKNOWN",
	"UPDATE_READY_PERSIST_FAILED",
	"UPDATE_RECEIPT_INVALID",
	"UPDATE_RETAINED_MANIFEST_INVALID",
	"UPDATE_STAGING_FAILED",
	"UPDATE_STAGING_OUTCOME_UNKNOWN",
	"UPDATE_STATE_UNREADABLE",
	// Preferences and notices.
	"UPDATE_AUTOMATIC_PREFERENCE_OUTCOME_UNKNOWN",
	"UPDATE_AUTOMATIC_PREFERENCE_UNREADABLE",
	"UPDATE_NOTICE_CHANGED",
	"UPDATE_PREFERENCES_UNREADABLE",
	"UPDATE_QUIT_PREFERENCE_OUTCOME_UNKNOWN",
	"UPDATE_QUIT_PREFERENCE_UNREADABLE",
	"UPDATE_WRITE_REFUSED",
}

// accepted reports whether code is one of the closed list.
func accepted(code string) bool { return rules.Recheckable(code) || slices.Contains(codes, code) }
