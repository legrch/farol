package delivery

import (
	"context"
	"strconv"

	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// ApplyCommand is one original edit under the publication it was previewed in.
type ApplyCommand struct {
	OperationID string
	Publication connector.Publication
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
		return nil, ErrEffectUnsettled
	}
	if _, exists := d.publications[cmd.OperationID]; exists || len(d.publications) >= MaxAttempts {
		return nil, ErrConsumed
	}
	if err := d.initialize(ctx); err != nil {
		// Only a failed or cut off read leaves the owner unattempted.
		if !d.initialAttempted {
			err = &Unread{cause: err}
		}
		return nil, err
	}
	generation, err := strconv.ParseUint(cmd.Publication.Generation, 10, 64)
	if err != nil {
		return nil, ErrInvalid
	}
	// Reserve before asking the owner of the attempts; a refused original Apply cannot be
	// silently repaired by another payload with the same operation identity.
	d.publications[cmd.OperationID] = cmd.Publication
	identity := d.dependencies.Identity
	selection := Selection{OperationID: cmd.OperationID, ProfileID: identity.ProfileID, OwnerID: identity.OwnerID, ComputerID: identity.ComputerID, ComputerGeneration: generation}
	permit, err := d.owner.begin(ctx, selection, EditInput{WorkspaceID: cmd.WorkspaceID, Operation: cmd.Operation})
	if err != nil {
		return nil, err
	}
	if _, err = d.owner.execute(ctx, permit); err != nil {
		return nil, &Unsettled{cause: err}
	}
	offer, err := d.offer(ctx, permit.Binding())
	if err != nil {
		return nil, &Unsettled{cause: err}
	}
	return &ApplyResult{Offer: offer}, nil
}

// Unsettled is an Apply that failed after its pending publication was saved: the
// edit may have run, so whatever the cause it is never a refusal.
type Unsettled struct{ cause error }

func (e *Unsettled) Error() string { return e.cause.Error() }

func (e *Unsettled) Unwrap() error { return e.cause }

// Unread is an Apply that ended while the owner was still reading the store, for
// the first time or before it saved the pending publication: nothing was saved or
// sent, and the next call reads again.
type Unread struct{ cause error }

func (e *Unread) Error() string { return e.cause.Error() }

func (e *Unread) Unwrap() error { return e.cause }
