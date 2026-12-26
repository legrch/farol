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
