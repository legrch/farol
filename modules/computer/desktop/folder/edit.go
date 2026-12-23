package folder

import (
	"context"
	"errors"

	"github.com/legrch/farol/modules/computer/app/ports/capability"
	"github.com/legrch/farol/modules/computer/app/services/delivery"
	connector "github.com/legrch/farol/modules/computer/domain/connector"
)

// Edits is the one guarded edit through the delivery owner. Publication is the
// approval published at a generation, which the edit is dispatched under.
type Edits struct {
	Delivery    *delivery.Delivery
	Publication func(ctx context.Context, generation uint64) (connector.Publication, error)
}

var _ capability.FolderEdits = Edits{}

// pendingBackend is the only record this owner observes.
const pendingBackend = "go-owner-v2"

var absent = errors.New("settings_delivery_unavailable")

// Ready reports a composed delivery owner.
func (e Edits) Ready(context.Context) error {
	if e.Delivery == nil || e.Publication == nil {
		return absent
	}
	return nil
}

// Apply saves the pending edit, sends it once and offers its outcome.
func (e Edits) Apply(ctx context.Context, edit capability.FolderEdit) (*capability.FolderOffer, error) {
	if err := e.Ready(ctx); err != nil {
		return nil, err
	}
	publication, err := e.Publication(ctx, edit.Generation)
	if err != nil {
		return nil, err
	}
	result, err := e.Delivery.Apply(ctx, delivery.ApplyCommand{OperationID: edit.OperationID, Publication: publication,
		WorkspaceID: edit.WorkspaceID, Operation: delivery.Edit{RelativePath: edit.RelativePath, ExpectedSHA256: edit.BeforeSHA256,
			Edits: []delivery.TextEdit{{OldText: edit.OldText, NewText: edit.NewText}}}})
	if err != nil {
		return nil, err
	}
	return offer(result.Offer), nil
}

// Observe offers the outcome of a saved pending edit and sends nothing.
func (e Edits) Observe(ctx context.Context, held capability.FolderPending) (*capability.FolderOffer, error) {
	if err := e.Ready(ctx); err != nil {
		return nil, err
	}
	result, err := e.Delivery.Observe(ctx, delivery.ObserveCommand{Pending: pending(held)})
	if err != nil {
		return nil, err
	}
	return offer(result.Offer), nil
}

// Acknowledge clears the pending edit of an offered outcome.
func (e Edits) Acknowledge(ctx context.Context, receipt capability.FolderReceipt) error {
	if err := e.Ready(ctx); err != nil {
		return err
	}
	_, err := e.Delivery.Acknowledge(ctx, delivery.AcknowledgeCommand{ReceiptID: receipt.ID, Pending: pending(receipt.Pending)})
	return err
}

func pending(held capability.FolderPending) delivery.Pending {
	backend := held.Backend
	if backend == "" {
		backend = pendingBackend
	}
	return delivery.Pending{Backend: backend, OperationID: held.OperationID, ProfileID: held.ProfileID, WorkspaceID: held.WorkspaceID,
		RelativePath: held.RelativePath, ComputerGeneration: held.ComputerGeneration, BeforeSHA256: held.BeforeSHA256,
		SubmittedAt: held.SubmittedAt}
}

var retentions = map[delivery.Retention]string{delivery.Durable: "durable", delivery.MemoryOnly: "memory_only"}

func offer(found delivery.Offer) *capability.FolderOffer {
	held := found.Pending
	out := &capability.FolderOffer{
		Receipt: capability.FolderReceipt{ID: found.ReceiptID, Pending: capability.FolderPending{Backend: held.Backend,
			OperationID: held.OperationID, ProfileID: held.ProfileID, WorkspaceID: held.WorkspaceID, RelativePath: held.RelativePath,
			BeforeSHA256: held.BeforeSHA256, SubmittedAt: held.SubmittedAt, ComputerGeneration: held.ComputerGeneration}},
		OperationID: held.OperationID, WorkspaceID: held.WorkspaceID, Retention: retentions[found.Retention],
	}
	result := found.Outcome
	if result == nil {
		return out
	}
	out.Phase = result.Phase
	if result.Failure != nil {
		out.Failure = result.Failure.Code
	}
	if written := result.Receipt; written != nil {
		out.Written = &capability.FolderWritten{RelativePath: written.RelativePath, Operation: written.Operation, Bytes: written.Bytes,
			Replacements: written.Replacements, BeforeSHA256: written.BeforeSHA256, AfterSHA256: written.AfterSHA256}
	}
	return out
}
