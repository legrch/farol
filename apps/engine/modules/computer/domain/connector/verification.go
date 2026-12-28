package connector

import (
	"encoding/hex"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// The app check is recorded as pending before it is dispatched, so a lost reply
// or a restart can never turn the attempt back into a retry.

// PendingExpectation binds the one attempt that reported no click.
type PendingExpectation struct {
	TunnelID            string  `json:"tunnelId"`
	ConnectorGeneration uint64  `json:"connectorGeneration"`
	ComputerGeneration  uint64  `json:"computerGeneration"`
	RuntimeGeneration   string  `json:"runtimeGeneration"`
	ChallengeSHA256     string  `json:"challengeSha256"`
	BuildID             string  `json:"buildId"`
	WorkspaceID         *string `json:"workspaceId"`
}

// RecordPending marks the app check of the current runtime. It is refused over an
// unknown outcome of another cause, such as a key change: beside the mark that
// outcome would read as the check alone.
func RecordPending(settings Settings, runtimeGeneration string) (Delta, error) {
	runtime := settings.Connector.Runtime
	if runtime == nil || runtime.RuntimeGeneration != runtimeGeneration {
		return Delta{}, RefusedInput
	}
	if settings.Connect.OutcomeUnknown && !settings.Connector.AppPending() {
		return Delta{}, RefusedUnknown
	}
	pending := true
	action := "Check the pending ChatGPT connection result before sending another check."
	next := settings
	next.Revision++
	next.Connector.AppVerificationPending = &pending
	next.Connect.OutcomeUnknown = true
	next.Connect.NeedsAction = &action
	return Apply(settings, next, false)
}

// ClearPending withdraws the mark of an attempt that is known to have stopped
// before sending. Any changed binding stays outcome-unknown.
func ClearPending(settings Settings, expected PendingExpectation) (Delta, error) {
	connector := settings.Connector
	runtime, challenge := connector.Runtime, connector.Challenge
	if !settings.Connect.OutcomeUnknown ||
		settings.Computer.Generation != expected.ComputerGeneration ||
		!settings.Computer.selects(expected.WorkspaceID) ||
		connector.TunnelID == nil || *connector.TunnelID != expected.TunnelID ||
		connector.Generation != expected.ConnectorGeneration ||
		runtime == nil || runtime.State != RuntimeReady ||
		runtime.RuntimeGeneration != expected.RuntimeGeneration ||
		runtime.BuildID != expected.BuildID ||
		challenge == nil || challenge.ChallengeSHA256 != expected.ChallengeSHA256 ||
		challenge.RuntimeGeneration != expected.RuntimeGeneration {
		return Delta{}, RefusedInput
	}
	pending := false
	action := "The app check stopped before sending. Reconnect to prepare a new challenge."
	next := settings
	next.Revision++
	next.Connector.AppVerificationPending = &pending
	next.Connect.OutcomeUnknown = false
	next.Connect.NeedsAction = &action
	return Apply(settings, next, true)
}

// ConnectorVerification is one content-free observation from this exact live
// owner. Root records it only after List, or an explicitly empty Catalogue,
// succeeds and its final disclosure guard passes. Catalogue proves no file access.
// It contains no entries or restored proof.
type ConnectorVerification struct {
	Host            Host
	Binding         authority.Binding
	ChallengeDigest [32]byte
	WorkspaceID     string
	CallID          string
	EntryCount      uint32
	Truncated       bool
	Catalogue       bool
}

// Answers reports a proof of the scope's workspace and challenge. A scope's
// attachment digest is made through a port, so its owner compares that itself.
func (v ConnectorVerification) Answers(scope Scope) bool {
	return v.WorkspaceID == scope.WorkspaceID && v.Challenged(scope.ChallengeDigest)
}

// Challenged reports a proof of the challenge with this digest, which is
// lower-case hex.
func (v ConnectorVerification) Challenged(digest string) bool {
	return hex.EncodeToString(v.ChallengeDigest[:]) == digest
}
