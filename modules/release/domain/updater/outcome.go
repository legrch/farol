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
