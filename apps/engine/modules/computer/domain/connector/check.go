// Package connector owns the saved connector settings, start, close and resume.
// It records each explicit connection check as a single immutable attempt.
// A confirmed check grants no access and proves no provider authentication.
package connector

import (
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/check"
)

var (
	ErrRefused = errors.New("COMPUTER_CONNECTION_CHECK_REFUSED")
	ErrUnknown = errors.New("COMPUTER_CONNECTION_CHECK_OUTCOME_UNKNOWN")
	// ErrSendUnrecorded classifies an unknown outcome: the Send is durably
	// recorded, but the connector slot could not open the window in which an
	// argument-free status call acknowledges it. It is returned with ErrUnknown.
	ErrSendUnrecorded = errors.New("COMPUTER_CONNECTION_CHECK_SEND_UNRECORDED")
	// ErrBusy refuses a step of a check while a start or a change holds the
	// connector's slot: nothing was recorded, armed or sent.
	ErrBusy = errors.New("COMPUTER_CONNECTION_CHECK_BUSY")
)

// Request is captured BEFORE mode/scope resolution. Its fingerprint covers the
// validated immutable caller command and route identity. Same ID with different
// fingerprint never becomes a fresh attempt after a lost reply.
type Request struct {
	OperationID string `json:"operationId"`
	Fingerprint string `json:"fingerprint"`
	ProfileID   string `json:"profileId"`
	OwnerID     string `json:"ownerId"`
	ComputerID  string `json:"computerId"`
}

type (
	Scope = check.Scope
	Mode  = check.Mode
)

const (
	Bootstrap = check.Bootstrap
	Status    = check.Status
)

func ValidRequest(r Request) bool {
	return check.ValidOperationID(r.OperationID) && digest.Valid(r.Fingerprint) &&
		check.ValidIdentity(r.ProfileID) && check.ValidIdentity(r.OwnerID) &&
		check.ValidIdentity(r.ComputerID)
}

func ValidScope(scope Scope) bool { return check.ValidScope(scope) }

// Prompt selects the one tool for the recorded check.
func Prompt(scope Scope) string { return check.Prompt(scope) }

// CheckCorrelation binds a receipt to the original check and runtime.
func CheckCorrelation(parentID, scopeDigest, checkID, proofDigest, runtimeID string) (string, error) {
	return check.CheckCorrelation(parentID, scopeDigest, checkID, proofDigest, runtimeID)
}

// ObserveStatus acknowledges an armed status check or echoes its confirmed ID.
func ObserveStatus(expected, acknowledged string, sendRecorded, socket bool, query *string) (acknowledge bool, echo *string) {
	return check.ObserveStatus(expected, acknowledged, sendRecorded, socket, query)
}
