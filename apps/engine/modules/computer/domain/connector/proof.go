package connector

import (
	"crypto/sha256"
	"encoding/hex"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/check"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	"slices"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// PrepareChallenge saves a new challenge for the ready runtime of the current
// connector generation, Computer generation and build.
func PrepareChallenge(settings Settings, request ChallengeRequest, now string) (Delta, error) {
	connector := settings.Connector
	runtime := connector.Runtime
	if runtime == nil || runtime.State != RuntimeReady ||
		runtime.ConnectorGeneration != connector.Generation ||
		runtime.RuntimeGeneration != request.RuntimeGeneration ||
		runtime.ComputerGeneration != request.ComputerGeneration ||
		runtime.BuildID != request.BuildID ||
		request.ComputerGeneration != settings.Computer.Generation {
		return Delta{}, RefusedInput
	}
	digest := sha256.Sum256([]byte(request.Challenge))
	next := settings
	next.Revision++
	next.Connector.Challenge = &Challenge{
		Value: request.Challenge, ChallengeSHA256: hex.EncodeToString(digest[:]),
		RuntimeGeneration: request.RuntimeGeneration, ComputerGeneration: request.ComputerGeneration,
		BuildID: request.BuildID, PreparedAt: now,
	}
	next.Connector.Attachment = nil
	action := "Attach this connector in ChatGPT, run the one-time challenge, then check its receipt."
	next.Connect.Visited, next.Connect.Skipped, next.Connect.Configured = true, false, true
	next.Connect.Reachable = Reachable
	next.Connect.Verified = nil
	next.Connect.NeedsAction = &action
	next.Connect.Unavailable = nil
	next.Connect.OutcomeUnknown = settings.Connect.OutcomeUnknown || connector.AppPending()
	return Apply(settings, next, false)
}

// Attach saves the answered challenge. The proof must name the exact tunnel,
// client, ready runtime, prepared challenge, Computer generation and a known
// workspace, so it settles the pending app check and the unknown flag.
func Attach(settings Settings, proof AttachmentProof, now string) (Delta, error) {
	connector := settings.Connector
	runtime, challenge := connector.Runtime, connector.Challenge
	if connector.TunnelID == nil || connector.TunnelClient == nil ||
		runtime == nil || runtime.State != RuntimeReady ||
		runtime.ConnectorGeneration != connector.Generation ||
		runtime.RuntimeGeneration != proof.RuntimeGeneration ||
		runtime.ComputerGeneration != proof.ComputerGeneration ||
		runtime.BuildID != proof.BuildID ||
		challenge == nil || challenge.ChallengeSHA256 != proof.ChallengeSHA256 ||
		challenge.RuntimeGeneration != proof.RuntimeGeneration ||
		challenge.ComputerGeneration != proof.ComputerGeneration ||
		challenge.BuildID != proof.BuildID ||
		!settings.Computer.holds(proof.WorkspaceID) ||
		proof.ComputerGeneration != settings.Computer.Generation {
		return Delta{}, RefusedInput
	}
	attachment := &Attachment{
		AttachmentProof: proof, TunnelID: *connector.TunnelID,
		ConnectorGeneration: connector.Generation, VerifiedAt: now,
	}
	pending := false
	next := settings
	next.Revision++
	next.Connector.Challenge = nil
	next.Connector.Attachment, next.Connector.LastVerifiedAttachment = attachment, attachment
	next.Connector.AppVerificationPending = &pending
	next.Connect.Visited, next.Connect.Skipped, next.Connect.Configured = true, false, true
	next.Connect.Reachable = Reachable
	next.Connect.Verified = &Verification{
		Profile: connector.Profile, ConfigRevision: connector.Generation, WorkspaceID: proof.WorkspaceID,
		RuntimeGeneration: proof.RuntimeGeneration, BuildID: proof.BuildID,
		Protocol: connector.TunnelClient.Protocol, VerifiedAt: now,
	}
	next.Connect.NeedsAction = nil
	next.Connect.Unavailable = nil
	next.Connect.OutcomeUnknown = false
	return Apply(settings, next, true)
}

// holds reports whether a proof's workspace is one the settings know: nil only
// when no folder is configured.
func (c Computer) holds(workspaceID *string) bool {
	if workspaceID == nil {
		return len(c.Workspaces) == 0
	}
	return slices.ContainsFunc(c.Workspaces, func(w Workspace) bool { return w.WorkspaceID == *workspaceID })
}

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
func (v ConnectorVerification) Answers(scope check.Scope) bool {
	return v.WorkspaceID == scope.WorkspaceID && v.Challenged(scope.ChallengeDigest)
}

// Challenged reports a proof of the challenge with this digest, which is
// lower-case hex.
func (v ConnectorVerification) Challenged(digest string) bool {
	return hex.EncodeToString(v.ChallengeDigest[:]) == digest
}

// An app verification is claimed by creating one file exclusively, before the
// first possible Send. The presence of the file alone consumes the challenge,
// whatever its schema, and however partial it is.

// ClaimName is the one name of the claim of a challenge, for every writer and
// reader of it.
func ClaimName(challengeSHA256 string) string { return "app-verification-" + challengeSHA256 + ".json" }

// SeparateClaim is what a claim the owner authorized separately also records.
type SeparateClaim struct {
	AttemptID string
	Expected  SeparateScope
	Binding   wire.Binding
}

// ClaimRecord is the bytes of a claim: schema 1, or schema 2 for a separate
// check, in the member order the desktop wrote.
func ClaimRecord(challengeSHA256 string, at time.Time, separate *SeparateClaim) []byte {
	schema := uint64(1)
	if separate != nil {
		schema = 2
	}
	record := document.New(
		document.Pair{Key: "schema", Value: schema},
		document.Pair{Key: "challengeSha256", Value: challengeSHA256},
		document.Pair{Key: "attemptedAt", Value: at.UTC().Format("2006-01-02T15:04:05.000Z")},
	)
	if separate != nil {
		expected, binding := separate.Expected, separate.Binding
		var workspace any
		if expected.WorkspaceID != nil {
			workspace = *expected.WorkspaceID
		}
		record = record.With("attemptId", separate.AttemptID).
			With("kind", "owner-authorized-separate-check").
			With("expected", document.New(
				document.Pair{Key: "ownerAuthorized", Value: true},
				document.Pair{Key: "tunnelId", Value: expected.TunnelID},
				document.Pair{Key: "appName", Value: expected.AppName},
				document.Pair{Key: "connectorGeneration", Value: expected.ConnectorGeneration},
				document.Pair{Key: "computerGeneration", Value: expected.ComputerGeneration},
				document.Pair{Key: "runtimeGeneration", Value: expected.RuntimeGeneration},
				document.Pair{Key: "challengeSha256", Value: expected.ChallengeSHA256},
				document.Pair{Key: "buildId", Value: expected.BuildID},
				document.Pair{Key: "workspaceId", Value: workspace},
			)).
			With("binding", document.New(
				document.Pair{Key: "buildId", Value: binding.BuildID},
				document.Pair{Key: "profileId", Value: binding.ProfileID},
				document.Pair{Key: "backendGeneration", Value: binding.BackendGeneration},
				document.Pair{Key: "runtimeId", Value: binding.RuntimeID},
				document.Pair{Key: "connectorGeneration", Value: binding.ConnectorGeneration},
			)).
			With("predecessorOutcome", "unknown")
	}
	return append(document.Compact(record), '\n')
}
