package delivery

import (
	"context"
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
)

// ApplyCommand is one original edit under the publication it was previewed in.
type ApplyCommand struct {
	OperationID string
	Publication wire.Publication
	WorkspaceID string
	Operation   Edit
}

type ApplyResult struct{ Offer Offer }

// Apply saves the pending publication, dispatches its edit once and offers the
// outcome.
func (d *Capability) Apply(ctx context.Context, cmd ApplyCommand) (*ApplyResult, error) {
	d.dependencies.Gate.Lock()
	defer d.dependencies.Gate.Unlock()
	if d.frozen {
		return nil, errEffectUnsettled
	}
	if _, exists := d.publications[cmd.OperationID]; exists || len(d.publications) >= maxAttempts {
		return nil, errConsumed
	}
	if err := d.initialize(ctx); err != nil {
		// Only a failed or cut off read leaves the owner unattempted.
		if !d.initialAttempted {
			err = &unread{cause: err}
		}
		return nil, err
	}
	generation, err := strconv.ParseUint(cmd.Publication.Generation, 10, 64)
	if err != nil {
		return nil, errInvalid
	}
	// Reserve before asking the owner of the attempts; a refused original Apply cannot be
	// silently repaired by another payload with the same operation identity.
	d.publications[cmd.OperationID] = cmd.Publication
	identity := d.dependencies.Identity
	selection := capability.EditSelection{OperationID: cmd.OperationID, ProfileID: identity.ProfileID, OwnerID: identity.OwnerID, ComputerID: identity.ComputerID, ComputerGeneration: generation}
	permit, err := d.owner.begin(ctx, selection, capability.EditInput{WorkspaceID: cmd.WorkspaceID, Operation: cmd.Operation})
	if err != nil {
		return nil, err
	}
	if _, err = d.owner.execute(ctx, permit); err != nil {
		return nil, &unsettled{cause: err}
	}
	offer, err := d.offer(ctx, permit.Binding())
	if err != nil {
		return nil, &unsettled{cause: err}
	}
	return &ApplyResult{Offer: offer}, nil
}

// unsettled is an Apply that failed after its pending publication was saved: the
// edit may have run, so whatever the cause it is never a refusal.
type unsettled struct{ cause error }

func (e *unsettled) Error() string { return e.cause.Error() }

func (e *unsettled) Unwrap() error { return e.cause }

// unread is an Apply that ended while the owner was still reading the store, for
// the first time or before it saved the pending publication: nothing was saved or
// sent, and the next call reads again.
type unread struct{ cause error }

func (e *unread) Error() string { return e.cause.Error() }

func (e *unread) Unwrap() error { return e.cause }
