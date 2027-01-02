package capability

import (
	"context"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

type WithConnectorCurrentParams struct {
	Host    connector.Host
	Inspect func(bool) error
}

// CurrentConnectorGuard is mandatory, root-selected and synchronous; its entry
// performs no IO. It serializes host/settings fences with inspect exactly once.
// Only MutationRequest.WithPublication may perform bounded final native file
// publication/verification/guarded undo inside inspect; other IO stays outside.
// Trusted root approval renewal may perform one final prepared Store snapshot
// rename here; its staging, durability and readback stay outside these gates.
// true requires this exact authenticated host lifetime and unchanged policy
// seal; time-only approval renewal is permitted. No permissive default exists.
// Lock order: AccessSnapshot -> connector owner -> guard. Fence changes release
// the guard before withdrawing the owner; no guard-held path may acquire Store
// or the connector owner. Neither inspect nor the guard may reenter these owners.
// Authentication, physical host qualification and shutdown remain root duties.
type CurrentConnectorGuard interface {
	WithConnectorCurrent(context.Context, WithConnectorCurrentParams) error
}

type WithdrawConnectorForStopParams struct {
	ParentID      string
	ParticipantID string
}

// ConnectorLaunch is constructor-only input. Root mints the admission SessionID,
// work-scope TaskID, owner TaskEpoch, participant and TurnCorrelation; no provider
// thread/turn IDs are mapped here. Root alone selects the bounded policy/role.
// Approval is the original trusted owner policy, not a persisted liveness proof.
type ConnectorLaunch struct {
	Host            connector.Host
	Admission       authority.Admission
	Participant     authority.ParticipantAdmission
	TurnCorrelation string
	Approval        authority.Approval
}

// ConnectorPublication contains known readback of a NEW original participant
// publication, or of a live participant resumed by ResumeConnector. Neither
// restores positive liveness by itself: a fresh owner still has to pass its own
// host guard. An error or incomplete result is unavailable even if bytes may
// have committed.
type ConnectorPublication struct {
	Revision          uint64
	OriginalPublished bool
	Participant       authority.Participant
	Approval          authority.Approval
}

// ConnectorJournal is the connector's participant over the existing sole access
// Store. It owns no registry, journal or retry engine. Publish is one-shot CAS
// with exact original readback. Withdraw uses known revision/readback; all calls run OUTSIDE the connector gate.
//
// ResumeConnector serves a later owner in the SAME backend lifetime and
// connector generation. It writes nothing: it reads back the exact live,
// unrevoked participant that an earlier owner published, under unchanged approval
// policy. A revoked, missing or differently sealed participant is refused, never
// re-admitted or restored.
//
// WithdrawConnectorForStop consumes a participant for a single matching C7
// parent in the SAME runtime. It cannot replace WithdrawConnector or allow
// generic Status while original-stop custody is pending.
type ConnectorJournal interface {
	repoport.AccessRepository
	PublishConnector(context.Context, ConnectorLaunch) (ConnectorPublication, error)
	ResumeConnector(context.Context, ConnectorLaunch) (ConnectorPublication, error)
	WithdrawConnector(context.Context, string) error
	WithdrawConnectorForStop(context.Context, WithdrawConnectorForStopParams) error
}

// SlotHome reads each fact from the root when the slot asks for it.
type SlotHome[A any] interface {
	Composed() bool
	Writes() bool
	Guarded(A) bool
	Joins(A) bool
	Routed(A) bool
	Issues(A) bool
	Sealed(A) authority.Approval
	Admit(context.Context, AdmitParams[A]) (Execution, error)
	Current(context.Context, CurrentParams[A]) error
}

type AdmitParams[A any] struct {
	Attachment A
	Kind       authority.Capability
}

type CurrentParams[A any] struct {
	Attachment A
	Host       connector.Host
	Inspect    func(bool) error
}
