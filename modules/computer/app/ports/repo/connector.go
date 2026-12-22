package repo

import (
	"context"

	"github.com/legrch/farol/modules/computer/domain/authority"
)

// ConnectorHost is an immutable exact host lifetime selected by trusted root.
// None of these values or the execution IDs may come from an MCP request body.
type ConnectorHost struct {
	ProfileID, BackendGeneration, BuildID, RuntimeID, LaunchDigest string
	ConnectorGeneration                                            uint64
}

// ConnectorLaunch is constructor-only input. Root mints the admission SessionID,
// work-scope TaskID, owner TaskEpoch, participant and TurnCorrelation; no provider
// thread/turn IDs are mapped here. Root alone selects the bounded policy/role.
// Approval is the original trusted owner policy, not a persisted liveness proof.
type ConnectorLaunch struct {
	Host            ConnectorHost
	Admission       authority.Admission
	Participant     authority.ParticipantAdmission
	TurnCorrelation string
	Approval        authority.Approval
	// VerificationChallenge is the expected challenge digest computed by root.
	// Zero disables verification for existing source fixtures. It is never wire input.
	VerificationChallenge [32]byte
}

// ConnectorPublication contains known readback of a NEW original participant
// publication, or of a live participant resumed by ConnectorResumer. Neither
// restores positive liveness by itself: a fresh owner still has to pass its own
// host guard. An error or incomplete result is unavailable even if bytes may
// have committed.
type ConnectorPublication struct {
	Revision          uint64
	OriginalPublished bool
	Participant       authority.Participant
	Approval          authority.Approval
}

// ConnectorJournal adapts the existing sole access Store. It owns no registry,
// journal or retry engine. Publish is one-shot CAS with exact original readback.
// Withdraw uses known revision/readback; all calls run OUTSIDE the connector gate.
type ConnectorJournal interface {
	AccessRepository
	PublishConnector(context.Context, ConnectorLaunch) (ConnectorPublication, error)
	WithdrawConnector(context.Context, string) error
}

// ConnectorResumer is an optional consumer-owned capability selected by trusted
// root for a later owner in the SAME backend lifetime and connector generation.
// It writes nothing: it reads back the exact live, unrevoked participant that an
// earlier owner published, under unchanged approval policy. A revoked, missing
// or differently sealed participant is refused, never re-admitted or restored.
type ConnectorResumer interface {
	ResumeConnector(context.Context, ConnectorLaunch) (ConnectorPublication, error)
}

// OriginalStopWithdrawer is an optional consumer-owned capability selected by
// trusted Go composition for a single matching C7 parent in the SAME runtime.
// It cannot replace ordinary ConnectorJournal.WithdrawConnector or allow
// generic Status while original-stop custody is pending.
type OriginalStopWithdrawer interface {
	WithdrawConnectorForStop(context.Context, string, string) error
}
