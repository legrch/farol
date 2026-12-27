package updater

import "time"

// EntryBudget is the original absolute bound of one updater process, shared
// by the closed and live entries. The request's waitSeconds (at most 120
// seconds) arrives inside the one-shot request and cannot be read before
// request work, so the entry fixes the bound at process start: it is captured
// before any request IO, never restarted, and no later phase or context can
// extend it. It is deliberately not tightened by waitSeconds.
//
// The desktop owns the waits that precede execution, all of them inside this
// one bound: readiness for the acknowledgement (at most 300 seconds, the
// launcher's readinessTimeoutMs ceiling), then the updater's own wait for the
// predecessor to exit or for the continuation frame (at most the 120 seconds
// waitSeconds admits). 600 seconds is those two maxima plus 180 seconds for the
// staged copy, verification, promotion (with PromotionWaitSeconds for a held
// lease) and relaunch.
const EntryBudget = 600 * time.Second

// A closed update from outside the application checks and copies its package for
// at most PreflightBudget before it asks for the Quit, and waits at most QuitWait
// for the desktop to end and its engine to give the profile up. After the
// preflight there is still a whole EntryBudget for it and for its helper.
const (
	PreflightBudget = 300 * time.Second
	QuitWait        = 120 * time.Second
)

// PromotionWaitSeconds is how long the live updater keeps asking for a held
// promotion lease after the predecessor exited. A launch in that window holds
// the lease while it hashes the app and then refuses itself. WaitUntil applies it,
// so the wait never passes the original bound.
const PromotionWaitSeconds = 60

// reopenReserve is what the entry budget keeps past the predecessor's exit: the
// promotion wait, measuring the installed app again and the open.
const reopenReserve = 180 * time.Second

// GoneUntil bounds asking whether a predecessor that outlived the wait has left:
// as late as still leaves room to reopen the app, never before the wait's end.
func GoneUntil(until, waitUntil time.Time) time.Time {
	if latest := until.Add(-reopenReserve); latest.After(waitUntil) {
		return latest
	}
	return waitUntil
}

// WaitUntil is the live predecessor's exit bound: waitSeconds from now, never
// beyond the original bound.
func WaitUntil(until, now time.Time, waitSeconds int) time.Time {
	if budget := now.Add(time.Duration(waitSeconds) * time.Second); budget.Before(until) {
		return budget
	}
	return until
}
