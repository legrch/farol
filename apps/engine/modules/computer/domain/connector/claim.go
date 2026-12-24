package connector

import (
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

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
	Binding   Binding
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
