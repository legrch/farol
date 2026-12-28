// Package delivery owns pending Settings edit delivery policy only.
// It neither owns a settings database nor admits native effects.
package delivery

import (
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/delivery"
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

// The store of the pending edit is a port that its neighbour answers; these are
// its names inside this package.
type (
	Identity    = delivery.Identity
	Pending     = delivery.Pending
	Snapshot    = delivery.Snapshot
	Change      = delivery.Change
	Publication = delivery.Publication
	SaveResult  = delivery.Saved
	Store       = repo.DeliveryStore
)

const (
	Committed          = delivery.Committed
	NotWritten         = delivery.NotWritten
	PublicationUnknown = delivery.Unknown
)
