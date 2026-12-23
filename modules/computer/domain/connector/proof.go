package connector

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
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
