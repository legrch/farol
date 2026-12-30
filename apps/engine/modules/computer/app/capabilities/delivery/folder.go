package delivery

import (
	"context"
	"errors"
	"fmt"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// Folders is the one guarded edit of the folder commands through the delivery
// owner. An edit is dispatched under the approval published at its generation.
type Folders struct {
	Delivery    *Capability
	Publication capability.FolderPublication
}

var _ capability.FolderEdits = Folders{}

// mutationOwner is the sole mutation owner of a launch, which composes the
// delivery of its edits over a store.
type mutationOwner interface {
	Delivery(repo.DeliveryStore) (*Capability, error)
}

// NewFolders composes the edit of the folder commands: the mutation owner's
// delivery over the store, dispatched under the published approval. Each call
// makes a delivery with its own fences, so a launch composes the one for its
// mutation owner and no other. A launch whose mutation owner is optional and
// absent has no edit, and the commands refuse it before anything is saved.
func NewFolders[M interface {
	comparable
	mutationOwner
}](mutations M, store repo.DeliveryStore, publication capability.FolderPublication) (Folders, error) {
	var none M
	if mutations == none {
		return Folders{}, nil
	}
	if store == nil || publication == nil {
		return Folders{}, absent
	}
	composed, err := mutations.Delivery(store)
	if err != nil {
		return Folders{}, err
	}
	return Folders{Delivery: composed, Publication: publication}, nil
}

var absent = errors.New("settings_delivery_unavailable")

// Ready reports a composed delivery owner.
func (e Folders) Ready(context.Context) error {
	if e.Delivery == nil || e.Publication == nil {
		return absent
	}
	return nil
}

// proven marks a failure which proves that nothing was sent or written: an
// Apply that could not read its store before it saved the pending edit says so
// itself. The delivery owner answers a cancellation as itself only before its
// publication: during it the answer is its own doubt, and after a dispatch it is
// unsettled, whatever the cause.
func proven(ctx context.Context, err error) error {
	var unsettled *unsettled
	var unread *unread
	switch {
	case errors.As(err, &unsettled):
	case errors.As(err, &unread), errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded),
		ctx.Err() != nil && errors.Is(err, errNotWritten):
		return fmt.Errorf("%w: %w", capability.EditUnsent, err)
	}
	return err
}

// open refuses a request that is already over before it reaches the delivery
// owner.
func (e Folders) open(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return proven(ctx, err)
	}
	return e.Ready(ctx)
}

// published answers the receipt an edit is dispatched under. The mutation owner
// renews the approval and takes the lease of this receipt itself, so a
// withdrawal after the look is refused there. A refusal here is before anything
// is saved or sent.
func (e Folders) published(ctx context.Context, generation uint64) (wire.Publication, error) {
	found, err := e.Publication.Published(ctx, generation)
	var refusal *rules.Failure
	if errors.As(err, &refusal) && !refusal.Unknown {
		err = fmt.Errorf("%w: %w", capability.EditUnsent, err)
	}
	return found, err
}

// Apply saves the pending edit, sends it once and offers its outcome.
func (e Folders) Apply(ctx context.Context, edit capability.FolderEdit) (*capability.FolderOffer, error) {
	if err := e.open(ctx); err != nil {
		return nil, err
	}
	publication, err := e.published(ctx, edit.Generation)
	if err != nil {
		return nil, proven(ctx, err)
	}
	result, err := e.Delivery.Apply(ctx, ApplyCommand{OperationID: edit.OperationID, Publication: publication,
		WorkspaceID: edit.WorkspaceID, Operation: Edit{RelativePath: edit.RelativePath, ExpectedSHA256: edit.BeforeSHA256,
			Edits: []state.TextEdit{{OldText: edit.OldText, NewText: edit.NewText}}}})
	if err != nil {
		return nil, proven(ctx, err)
	}
	return shown(result.Offer), nil
}

// Observe offers the outcome of a saved pending edit and sends nothing.
func (e Folders) Observe(ctx context.Context, held capability.FolderPending) (*capability.FolderOffer, error) {
	if err := e.open(ctx); err != nil {
		return nil, err
	}
	result, err := e.Delivery.Observe(ctx, ObserveCommand{Pending: saved(held)})
	if err != nil {
		return nil, proven(ctx, err)
	}
	return shown(result.Offer), nil
}

// Acknowledge clears the pending edit of a shown outcome.
func (e Folders) Acknowledge(ctx context.Context, receipt capability.FolderReceipt) error {
	if err := e.Ready(ctx); err != nil {
		return err
	}
	_, err := e.Delivery.Acknowledge(ctx, AcknowledgeCommand{ReceiptID: receipt.ID, Pending: saved(receipt.Pending)})
	return proven(ctx, err)
}

func saved(held capability.FolderPending) Pending {
	return Pending{Backend: held.Backend, OperationID: held.OperationID, ProfileID: held.ProfileID, WorkspaceID: held.WorkspaceID,
		RelativePath: held.RelativePath, ComputerGeneration: held.ComputerGeneration, BeforeSHA256: held.BeforeSHA256,
		SubmittedAt: held.SubmittedAt}
}

var retentions = map[Retention]string{Durable: "durable", MemoryOnly: "memory_only"}

func shown(found Offer) *capability.FolderOffer {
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
		out.Written = &rules.Written{RelativePath: written.RelativePath, Operation: written.Operation, Bytes: written.Bytes,
			Replacements: written.Replacements, BeforeSHA256: written.BeforeSHA256, AfterSHA256: written.AfterSHA256}
	}
	return out
}
