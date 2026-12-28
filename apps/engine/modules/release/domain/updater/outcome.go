// Package updater holds the pure rules of the closed and live release
// updaters: their terminal outcome, its admitted values and their bounds.
package updater

import "regexp"

// Kind is how one updater run settled.
type Kind uint8

const (
	// Unknown: the effect may have happened. It is never retried.
	Unknown Kind = iota
	// Succeeded: the execution reported a phase without a code.
	Succeeded
	// Refused: a clean refusal or an execution result code.
	Refused
)

// Outcome is the terminal report of one run. OperationID is empty when the
// run has no usable operation ID; Code is empty only for a success.
type Outcome struct {
	Kind                     Kind
	Phase, Code, OperationID string
}

var (
	phasePattern = regexp.MustCompile(`^[a-z_]{1,40}$`)
	codePattern  = regexp.MustCompile(`^[a-z][a-z0-9_]{0,79}$`)
	idPattern    = regexp.MustCompile(`^[0-9a-f]{32}$`)
)

// Phase admits a reported phase.
func Phase(s string) bool { return phasePattern.MatchString(s) }

// Reported admits a phase that a recovery reports or reads back. Unlike Phase,
// which only bounds the form of a word on the wire, it is a closed list: a
// journal in any other phase says nothing that recovery may act on.
func Reported(phase string) bool {
	switch phase {
	case "refused", "prepared", "predecessor_saved", "new_installed", "verified", "rollback_started", "rolled_back", "cancelled", "launch_requested", "completed", "cancel_launch_requested", "cancel_completed", "rollback_launch_requested", "rollback_completed":
		return true
	}
	return false
}

// Code admits a reported refusal code.
func Code(s string) bool { return codePattern.MatchString(s) }

// ID admits an operation ID: 32 lowercase hex digits.
func ID(s string) bool { return idPattern.MatchString(s) }

// Lost is the unknown outcome. It names the operation only when its ID is
// usable, exactly as the original helper omits it without a request.
func Lost(operationID string) Outcome {
	o := Outcome{Kind: Unknown, Phase: "unknown", Code: "internal"}
	if ID(operationID) {
		o.OperationID = operationID
	}
	return o
}

// Sent is the outcome after one refused frame was written for the sent
// operation: its own ID, phase and code govern. Any malformed value is lost
// under the run's operationID.
func Sent(operationID, sentID, phase, code string) Outcome {
	if !ID(sentID) || !Phase(phase) || !Code(code) {
		return Lost(operationID)
	}
	return Outcome{Kind: Refused, Phase: phase, Code: code, OperationID: sentID}
}

// Refusal is a clean application refusal of the operation.
func Refusal(operationID, phase, code string) Outcome {
	if !ID(operationID) || !Phase(phase) || !Code(code) {
		return Lost(operationID)
	}
	return Outcome{Kind: Refused, Phase: phase, Code: code, OperationID: operationID}
}

// Executed is an execution result: a phase without a code succeeded, a phase
// with a code is refused.
func Executed(operationID, phase, code string) Outcome {
	if !ID(operationID) || !Phase(phase) {
		return Lost(operationID)
	}
	if code == "" {
		return Outcome{Kind: Succeeded, Phase: phase, OperationID: operationID}
	}
	if !Code(code) {
		return Lost(operationID)
	}
	return Outcome{Kind: Refused, Phase: phase, Code: code, OperationID: operationID}
}

// Entries is which of the five bundles of an operation are on the disk.
type Entries struct{ App, Previous, Staged, Failed, Rejected bool }

// Sight is what a recovery has seen of an interrupted rollback. Entries and
// Matched are nil until it has looked; Matched says whether the installed app is
// the target and the previous one the source.
type Sight struct {
	Phase                string
	Unqualified, Recover bool
	Entries              *Entries
	Matched              *bool
}

// Judgment is what KeepsTarget concludes from a Sight.
type Judgment uint8

const (
	// Refuses: the predecessor cannot be restored and the target is not proven.
	// It is the zero value, so that nothing is concluded by omission.
	Refuses Judgment = iota
	// Unaffected: the rule does not apply, and the rollback goes on.
	Unaffected
	// SeeEntries and SeePair ask for the next look.
	SeeEntries
	SeePair
	// Keeps: the installed target stays.
	Keeps
)

// KeepsTarget judges a rollback that had started between versions whose
// predecessor state is unqualified: only a recovery may keep the installed
// target, and only when exactly it and its predecessor are on the disk.
func KeepsTarget(seen Sight) Judgment {
	switch {
	case seen.Phase != "rollback_started" || !seen.Unqualified:
		return Unaffected
	case !seen.Recover:
		return Refuses
	case seen.Entries == nil:
		return SeeEntries
	case *seen.Entries != Entries{App: true, Previous: true}:
		return Refuses
	case seen.Matched == nil:
		return SeePair
	case *seen.Matched:
		return Keeps
	}
	return Refuses
}
