package delivery

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// Apply saves the pending edit, sends it once and offers its outcome.
func (d *Capability) Apply(ctx context.Context, edit capability.FolderEdit) (*capability.FolderOffer, error) {
	if err := d.open(ctx); err != nil {
		return nil, err
	}
	publication, err := d.published(ctx, edit.Generation)
	if err != nil {
		return nil, proven(ctx, err)
	}
	offer, err := d.send(ctx, edit, publication)
	if err != nil {
		return nil, proven(ctx, err)
	}
	return offer, nil
}

// published answers the receipt an edit is dispatched under. The mutation owner
// renews the approval and takes the lease of this receipt itself, so a
// withdrawal after the look is refused there. A refusal here is before anything
// is saved or sent.
func (d *Capability) published(ctx context.Context, generation uint64) (identity.Publication, error) {
	found, err := d.dependencies.Publication.Acknowledged(ctx, generation)
	err = folder.Unpublished(err)
	var refusal *domain.FolderFailure
	if errors.As(err, &refusal) && !refusal.Unknown {
		err = fmt.Errorf("%w: %w", capability.EditUnsent, err)
	}
	return found, err
}

// send is the part of Apply under Gate.
func (d *Capability) send(ctx context.Context, edit capability.FolderEdit, publication identity.Publication) (*capability.FolderOffer, error) {
	d.dependencies.Gate.Lock()
	defer d.dependencies.Gate.Unlock()
	if d.frozen {
		return nil, errEffectUnsettled
	}
	if _, exists := d.publications[edit.OperationID]; exists || len(d.publications) >= maxAttempts {
		return nil, errConsumed
	}
	if err := d.initialize(ctx); err != nil {
		// Only a failed or cut off read leaves the owner unattempted.
		if !d.initialAttempted {
			err = &unread{cause: err}
		}
		return nil, err
	}
	generation, err := strconv.ParseUint(publication.Generation, 10, 64)
	if err != nil {
		return nil, errInvalid
	}
	// Reserve before asking the owner of the attempts; a refused original Apply cannot be
	// silently repaired by another payload with the same operation identity.
	d.publications[edit.OperationID] = publication
	named := d.dependencies.Identity
	selection := mutation.SettingsSelection{OperationID: edit.OperationID, ProfileID: named.ProfileID, OwnerID: named.OwnerID, ComputerID: named.ComputerID, ComputerGeneration: generation}
	permit, err := d.owner.begin(ctx, selection, capability.EditInput{WorkspaceID: edit.WorkspaceID, Operation: mutation.Edit{RelativePath: edit.RelativePath,
		ExpectedSHA256: edit.BeforeSHA256, Edits: []mutation.TextEdit{{OldText: edit.OldText, NewText: edit.NewText}}}})
	if err != nil {
		return nil, err
	}
	if _, err = d.owner.execute(ctx, permit, d.publications[edit.OperationID]); err != nil {
		return nil, &unsettled{cause: err}
	}
	offer, err := d.offer(ctx, permit.Binding())
	if err != nil {
		return nil, &unsettled{cause: err}
	}
	return offer, nil
}

// unsettled is an Apply that failed after its pending publication was saved: the
// edit may have run, so whatever the cause it is never a refusal.
type unsettled struct{ cause error }

func (e *unsettled) Error() string {
	return e.cause.Error()
}

func (e *unsettled) Unwrap() error { return e.cause }

// unread is an Apply that ended while the owner was still reading the store, for
// the first time or before it saved the pending publication: nothing was saved or
// sent, and the next call reads again.
type unread struct{ cause error }

func (e *unread) Error() string {
	return e.cause.Error()
}

func (e *unread) Unwrap() error { return e.cause }
