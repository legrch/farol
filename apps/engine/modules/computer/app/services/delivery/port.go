// Package delivery owns pending Settings edit delivery policy only.
// It neither owns a settings database nor admits native effects.
package delivery

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// The values of an edit are shared with the owner of the edits, which answers
// Outcomes: delivery owns neither a write operation nor another engine.
type (
	Selection     = capability.EditSelection
	EditInput     = capability.EditInput
	Edit          = state.Edit
	TextEdit      = state.TextEdit
	Observation   = capability.EditObservation
	Outcome       = state.Outcome
	EffectReceipt = state.EffectReceipt
	Failure       = state.OutcomeFailure
	Outcomes      = capability.EditOutcomes
)

// Gate serializes this service. Ports execute under it and must not reenter.
type Gate interface {
	Lock()
	Unlock()
}

// Identity is selected by trusted composition. Generation is the current
// computer publication, not a replacement for the original pending generation.
type Identity struct {
	ProfileID, OwnerID, ComputerID string
	Generation                     uint64
}

// Pending persists correlation only. Edit text remains in a live Permit.
type Pending struct {
	Backend                                           string // Exactly go-owner-v2, matching the existing pending tuple.
	OperationID, ProfileID, WorkspaceID, RelativePath string
	ComputerGeneration                                uint64
	BeforeSHA256, SubmittedAt                         string // Raw SHA and injected UTC RFC3339 timestamp.
}

type Snapshot struct {
	Revision uint64
	Current  Identity
	Pending  *Pending
	// True only for verified=null, reachable=unknown, outcomeUnknown=true
	// and the fixed "checking folder access" guidance, not merely verified=null.
	VerificationInvalidated bool
	// The folder that passed its check, empty for none. An invalidation withdraws
	// that, so after one it names the folder that was checked again.
	Checked string
	// Every approved folder, with when it last passed its check, empty where no
	// check of it stands. Only a Load gives them.
	Folders map[string]string
}

type Change struct {
	InvalidateVerification bool     // One-way request; never reverify or widen authority.
	Expected               Snapshot // Revision, current identity and exact previous pending.
	Next                   *Pending
}

type Publication uint8

const (
	Committed  Publication = iota + 1
	NotWritten             // Proven refusal before publication; no possible write.
	PublicationUnknown
)

type SaveResult struct {
	Publication Publication
	Readback    *Snapshot // Required only for Committed: exact durable readback.
}

// Store is a narrow mechanical CAS over the existing single configuration
// writer. It must preserve every unrelated value, and reject an expected-value
// mismatch before writing. Committed requires exact readback in the same call;
// error, lost reply or unproved refusal is PublicationUnknown, never NotWritten.
// Legacy/unrepresentable pending must be a Load error, never projected as nil.
// InvalidateVerification mechanically applies the exact one-way projection;
// Next=nil clears pending only and preserves the existing invalidation.
// Ports run under the supplied gate and must not reenter this service.
type Store interface {
	Load(context.Context) (Snapshot, error)
	CompareAndSet(context.Context, Change) (SaveResult, error)
}
