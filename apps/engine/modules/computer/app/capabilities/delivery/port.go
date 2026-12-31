// Package delivery owns the delivery of a pending Settings edit, which saves it
// before it is sent. It owns no settings database and makes no edit itself: those
// stay behind ports.
package delivery

import (
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/delivery"
	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

type (
	Edit    = state.Edit
	Outcome = state.Outcome
)

// Gate serializes one owner. Ports execute under it and must not reenter.
type Gate interface {
	Lock()
	Unlock()
}

// The store of the pending edit is a port that its neighbour answers; these are
// its names inside this package.
type (
	Identity    = delivery.Identity
	Pending     = delivery.Pending
	Publication = delivery.Publication
	SaveResult  = delivery.Saved
	Store       = repo.DeliveryStore
)

// IdentityOf names the delivery owner before the store supplies a generation.
func IdentityOf(root authority.PublicationIdentity) Identity {
	return Identity{OwnerID: root.OwnerID, ProfileID: root.ProfileID, ComputerID: root.ComputerID}
}
