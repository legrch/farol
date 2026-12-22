// Package intent is the Computer desktop adapter of the read intents: the
// admission of a preview through chat.turn and its approval, resolution,
// promotion, withdrawal and revocation. It decodes, checks the wire shape and
// maps; the owner decides and orders. Each action lives in its own file.
package intent

import (
	"context"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/ports/peer"
	intentsvc "github.com/legrch/farol/modules/computer/app/services/intent"
	"github.com/legrch/farol/modules/computer/domain/connector"
	"github.com/legrch/farol/transport/desktop"
)

// Owner is the consumer-owned view of the read intent owner.
type Owner interface {
	Admit(context.Context, intentsvc.AdmitCommand) (*intentsvc.AdmitResult, error)
	Approve(context.Context, intentsvc.ApproveCommand) (*intentsvc.ApproveResult, error)
	Revoke(context.Context, intentsvc.RevokeCommand) (*intentsvc.RevokeResult, error)
	Resolve(context.Context, intentsvc.ResolveCommand) (*intentsvc.ResolveResult, error)
	Promote(context.Context, intentsvc.PromoteCommand) (*intentsvc.PromoteResult, error)
	Withdraw(context.Context, intentsvc.WithdrawCommand) (*intentsvc.WithdrawResult, error)
}

// Publication maps a wire publication receipt, and Catalogue reads the host's
// configured models. Composition supplies both: neither belongs to this adapter.
type (
	Publication func(wire.ComputerAuthorityPublication) connector.Publication
	Catalogue   func(wire.ChatModelPolicy, []wire.ChatBrowserModelProfile) (peer.IntentCatalogue, error)
)

// Adapter serves the read intent methods over one Owner.
type Adapter struct {
	owner       Owner
	publication Publication
	catalogue   Catalogue
}

// New serves the methods over owner. A nil owner has no read intents behind it.
func New(owner Owner, publication Publication, catalogue Catalogue) *Adapter {
	return &Adapter{owner: owner, publication: publication, catalogue: catalogue}
}

// ForOwner serves the methods over the concrete owner that composition holds,
// which is a nil pointer until it is assigned; a nil pointer in the Owner
// interface would not compare as nil.
func ForOwner(owner *intentsvc.Service, publication Publication, catalogue Catalogue) *Adapter {
	if owner == nil {
		return New(nil, publication, catalogue)
	}
	return New(owner, publication, catalogue)
}

// Methods exposes the six read intent operations.
func (a *Adapter) Methods() map[string]desktop.Method {
	return map[string]desktop.Method{
		"chat.turn":                       a.admission(),
		"chat.readintent.account.approve": a.approval(),
		"chat.readintent.account.revoke":  a.revocation(),
		"chat.readintent.resolve":         a.resolution(),
		"chat.readintent.promote":         a.promotion(),
		"chat.readintent.withdraw":        a.withdrawal(),
	}
}

func receipt(a wire.ChatComputerAdmissionResponse) peer.IntentReceipt {
	return peer.IntentReceipt{OwnerID: a.OwnerId, SessionID: a.SessionId, TaskID: a.TaskId, TaskEpoch: a.TaskEpoch, ParticipantID: a.ParticipantId, TurnID: a.TurnId, Generation: a.Generation, OperationID: a.AdmissionOperationId, StoreRevision: a.StoreRevision}
}

// invalid reports a request the wire refuses, or an operation ID it cannot use.
func invalid(operation, shape string, value any) bool {
	return !desktop.ValidID(operation) || desktop.ValidateValue(shape, value) != nil
}
