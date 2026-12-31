// Package delivery owns the delivery of a pending Settings edit, which saves it
// before it is sent, and answers the folder commands with it. It owns no settings
// database and makes no edit itself: those stay behind ports.
package delivery

import (
	"context"
	"errors"
	"fmt"

	"github.com/legrch/farol/apps/engine/kernel/app/port/gate"
	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/delivery"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// DeliveryDependencies are selected by trusted composition. Gate serializes
// the Capability and with it the owner of the attempts built over it.
type DeliveryDependencies struct {
	Identity delivery.Identity // Generation is ignored; it comes from the first Load.
	// Gate serializes one owner. Ports execute under it and must not reenter.
	Gate     gate.Gate
	Store    repo.DeliveryStore
	Outcomes capability.SettingsEdits
	// Publication is the approval an edit is dispatched under: the one published
	// at its generation.
	Publication capability.FolderPublication
	Clock       port.Clock
	NewID       func() (string, error)
}

// Capability correlates one lifetime of the transport with one owner of the
// attempts. It loads lazily and once, reserves the publication of every Apply,
// gives each offered receipt one ID and freezes permanently for retirement.
// begin and execute stay within one Apply, so the host never owns an execution
// permit. An edit is dispatched under the approval published at its generation.
//
// Every call runs under Gate, and so do the Store and Outcomes ports: neither
// they nor the Store's own transport may call back into the Capability.
type Capability struct {
	dependencies             DeliveryDependencies
	owner                    *owner
	initialAttempted, frozen bool
	initialErr               error
	publications             map[string]wire.Publication
	receipts                 map[string]*receipt
	receiptIDs               map[string]string
}

var _ capability.FolderEdits = (*Capability)(nil)

// New returns a delivery that has read nothing yet.
func New(d DeliveryDependencies) (*Capability, error) {
	if d.Gate == nil || d.Store == nil || d.Outcomes == nil || d.Publication == nil || d.Clock == nil || d.NewID == nil {
		return nil, errInvalid
	}
	return &Capability{dependencies: d, publications: make(map[string]wire.Publication), receipts: make(map[string]*receipt), receiptIDs: make(map[string]string)}, nil
}

// initialize reads the store, and reconciles a retained pending over a second
// read, until both succeed. What was read then decides for this lifetime, a
// refusal of it included. A read that failed or was cut off decides nothing and
// leaves nothing behind.
func (d *Capability) initialize(ctx context.Context) error {
	if d.initialAttempted {
		return d.initialErr
	}
	snapshot, err := d.dependencies.Store.Load(ctx)
	if err != nil {
		// A load is a pure read, so its failure says nothing lasting.
		return err
	}
	identity := d.dependencies.Identity
	if !snapshot.Current.Same(identity) {
		d.initialAttempted, d.initialErr = true, errFenced
		return d.initialErr
	}
	attempts, err := newOwner(snapshot.Current, d.dependencies.Store, d.dependencies.Outcomes, d.dependencies.Clock)
	if err != nil {
		d.initialAttempted, d.initialErr = true, err
		return err
	}
	// Reconcile retained pending before this new owner can prove retirement.
	// This is exact observation only; neither edits nor permits are reconstructed.
	if snapshot.Pending != nil {
		_, err = attempts.observe(ctx, *snapshot.Pending)
		if err != nil && !refusedRecord(err) {
			return err
		}
	}
	d.owner, d.initialAttempted, d.initialErr = attempts, true, err
	return err
}

// refusedRecord is an answer about what was read, which reading it again would
// not change.
func refusedRecord(err error) bool {
	return errors.Is(err, errInvalid) || errors.Is(err, errConflict) || errors.Is(err, errFenced)
}

// offer registers one receipt ID per pending before the outcome crosses the wire,
// so the Outcomes port answers only what the wire can carry.
func (d *Capability) offer(ctx context.Context, pending delivery.Pending) (*capability.FolderOffer, error) {
	receipt, err := d.owner.offer(ctx, pending)
	if errors.Is(err, errNotReady) {
		return shown(pending, "", nil, 0), nil
	}
	if err != nil {
		return nil, err
	}
	id := d.receiptIDs[pending.OperationID]
	if id == "" {
		if len(d.receipts) >= maxAttempts {
			return nil, errCapacity
		}
		id, err = d.dependencies.NewID()
		if err != nil || id == "" || d.receipts[id] != nil {
			return nil, errFenced
		}
		d.receipts[id], d.receiptIDs[pending.OperationID] = receipt, id
	} else if d.receipts[id] != receipt {
		return nil, errInvalid
	}
	return shown(pending, id, receipt.Outcome(), receipt.Retention()), nil
}

// open refuses a request that is already over before it reaches the delivery
// owner.
func (d *Capability) open(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return proven(ctx, err)
	}
	return d.Ready(ctx)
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

func saved(held rules.Pending) delivery.Pending {
	return delivery.Pending{Backend: held.Backend, OperationID: held.OperationID, ProfileID: held.ProfileID, WorkspaceID: held.WorkspaceID,
		RelativePath: held.RelativePath, ComputerGeneration: held.ComputerGeneration, BeforeSHA256: held.BeforeSHA256,
		SubmittedAt: held.SubmittedAt}
}

var retentions = map[retention]string{durable: "durable", memoryOnly: "memory_only"}

// shown is one offer: the outcome found of the pending edit under its receipt,
// or the pending edit alone while it has none.
func shown(held delivery.Pending, id string, result *state.Outcome, kept retention) *capability.FolderOffer {
	out := &capability.FolderOffer{
		Receipt: capability.FolderReceipt{ID: id, Pending: rules.Pending{Backend: held.Backend,
			OperationID: held.OperationID, ProfileID: held.ProfileID, WorkspaceID: held.WorkspaceID, RelativePath: held.RelativePath,
			BeforeSHA256: held.BeforeSHA256, SubmittedAt: held.SubmittedAt, ComputerGeneration: held.ComputerGeneration}},
		OperationID: held.OperationID, WorkspaceID: held.WorkspaceID, Retention: retentions[kept],
	}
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
