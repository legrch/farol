package delivery

import (
	"context"
	"errors"
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// DeliveryDependencies are selected by trusted composition. Gate serializes
// Delivery and ServiceGate the Service built over it; they must be distinct,
// since Delivery holds its own while it calls that Service.
type DeliveryDependencies struct {
	Identity    Identity // Generation is ignored; it comes from the first Load.
	Gate        Gate
	ServiceGate Gate
	Store       Store
	Outcomes    Outcomes
	Clock       port.Clock
	NewID       func() (string, error)
}

// Delivery correlates one lifetime of the transport with one Service. It loads
// lazily and once, reserves the publication of every Apply, gives each offered
// Receipt one ID and freezes permanently for retirement. begin and execute stay
// within one Apply, so the host never owns an execution Permit.
//
// Every call runs under Gate, and so do the Store and Outcomes ports: neither
// they nor the Store's own transport may call back into Delivery.
type Delivery struct {
	dependencies             DeliveryDependencies
	service                  *Service
	initialAttempted, frozen bool
	initialErr               error
	publications             map[string]connector.Publication
	receipts                 map[string]*Receipt
	receiptIDs               map[string]string
}

func NewDelivery(d DeliveryDependencies) (*Delivery, error) {
	if d.Gate == nil || d.ServiceGate == nil || d.Store == nil || d.Outcomes == nil || d.Clock == nil || d.NewID == nil {
		return nil, ErrInvalid
	}
	return &Delivery{dependencies: d, publications: make(map[string]connector.Publication), receipts: make(map[string]*Receipt), receiptIDs: make(map[string]string)}, nil
}

// Offer is what Apply and Observe disclose. While the outcome is only prepared
// it names the retained pending alone; otherwise it carries the receipt's ID,
// outcome and retention.
type Offer struct {
	Pending   Pending
	ReceiptID string
	Outcome   *Outcome
	Retention Retention
}

// ApplyCommand is one original edit under the publication it was previewed in.
type ApplyCommand struct {
	OperationID string
	Publication connector.Publication
	WorkspaceID string
	Operation   Edit
}
type ApplyResult struct{ Offer Offer }

type ObserveCommand struct{ Pending Pending }
type ObserveResult struct{ Offer Offer }

type AcknowledgeCommand struct {
	ReceiptID string
	Pending   Pending
}
type AcknowledgeResult struct{}

type FreezeForRetirementCommand struct{}
type FreezeForRetirementResult struct{}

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

// Apply saves the pending publication, dispatches its edit once and offers the
// outcome.
func (d *Delivery) Apply(ctx context.Context, cmd ApplyCommand) (*ApplyResult, error) {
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
	// Reserve before calling the Service; a refused original Apply cannot be
	// silently repaired by another payload with the same operation identity.
	d.publications[cmd.OperationID] = cmd.Publication
	identity := d.dependencies.Identity
	selection := Selection{OperationID: cmd.OperationID, ProfileID: identity.ProfileID, OwnerID: identity.OwnerID, ComputerID: identity.ComputerID, ComputerGeneration: generation}
	permit, err := d.service.begin(ctx, selection, EditInput{WorkspaceID: cmd.WorkspaceID, Operation: cmd.Operation})
	if err != nil {
		return nil, err
	}
	if _, err = d.service.execute(ctx, permit); err != nil {
		return nil, &Unsettled{cause: err}
	}
	offer, err := d.offer(ctx, permit.Binding())
	if err != nil {
		return nil, &Unsettled{cause: err}
	}
	return &ApplyResult{Offer: offer}, nil
}

// Observe offers the outcome of a retained pending without dispatching. Offering
// an uncertainty can durably invalidate verification, so it is an effect.
func (d *Delivery) Observe(ctx context.Context, cmd ObserveCommand) (*ObserveResult, error) {
	d.dependencies.Gate.Lock()
	defer d.dependencies.Gate.Unlock()
	if d.frozen {
		return nil, ErrEffectUnsettled
	}
	if err := d.initialize(ctx); err != nil {
		return nil, err
	}
	offer, err := d.offer(ctx, cmd.Pending)
	if err != nil {
		return nil, err
	}
	return &ObserveResult{Offer: offer}, nil
}

// Acknowledge accepts only the ID this lifetime gave the receipt of exactly this
// pending. It never initializes: a lifetime that offered nothing has no receipt.
func (d *Delivery) Acknowledge(ctx context.Context, cmd AcknowledgeCommand) (*AcknowledgeResult, error) {
	d.dependencies.Gate.Lock()
	defer d.dependencies.Gate.Unlock()
	if d.frozen || d.service == nil {
		return nil, ErrInvalid
	}
	receipt := d.receipts[cmd.ReceiptID]
	if receipt == nil || receipt.Binding() != cmd.Pending {
		return nil, ErrInvalid
	}
	if err := d.service.ack(ctx, receipt); err != nil {
		return nil, err
	}
	return &AcknowledgeResult{}, nil
}

// FreezeForRetirement refuses every later call, then judges the lifetime. The
// freeze is permanent even when initialization fails. A nil Delivery was never
// composed and owes nothing.
func (d *Delivery) FreezeForRetirement(ctx context.Context, _ FreezeForRetirementCommand) (*FreezeForRetirementResult, error) {
	if d == nil {
		return &FreezeForRetirementResult{}, nil
	}
	d.dependencies.Gate.Lock()
	defer d.dependencies.Gate.Unlock()
	d.frozen = true
	if err := d.initialize(ctx); err != nil {
		return nil, err
	}
	if err := d.service.freeze(ctx); err != nil {
		return nil, err
	}
	return &FreezeForRetirementResult{}, nil
}

// initialize reads the store, and reconciles a retained pending over a second
// read, until both succeed. What was read then decides for this lifetime, a
// refusal of it included. A read that failed or was cut off decides nothing and
// leaves nothing behind.
func (d *Delivery) initialize(ctx context.Context) error {
	if d.initialAttempted {
		return d.initialErr
	}
	snapshot, err := d.dependencies.Store.Load(ctx)
	if err != nil {
		// A load is a pure read, so its failure says nothing lasting.
		return err
	}
	identity := d.dependencies.Identity
	if snapshot.Current.ProfileID != identity.ProfileID || snapshot.Current.OwnerID != identity.OwnerID || snapshot.Current.ComputerID != identity.ComputerID {
		d.initialAttempted, d.initialErr = true, ErrFenced
		return d.initialErr
	}
	service, err := New(snapshot.Current, d.dependencies.Store, reservation{d}, d.dependencies.Clock, d.dependencies.ServiceGate)
	if err != nil {
		d.initialAttempted, d.initialErr = true, err
		return err
	}
	// Reconcile retained pending before this new owner can prove retirement.
	// This is exact observation only; neither edits nor permits are reconstructed.
	if snapshot.Pending != nil {
		_, err = service.observe(ctx, *snapshot.Pending)
		if err != nil && !refusedRecord(err) {
			return err
		}
	}
	d.service, d.initialAttempted, d.initialErr = service, true, err
	return err
}

// refusedRecord is an answer about what was read, which reading it again would
// not change.
func refusedRecord(err error) bool {
	return errors.Is(err, ErrInvalid) || errors.Is(err, ErrConflict) || errors.Is(err, ErrFenced)
}

// offer registers one receipt ID per pending before the outcome crosses the wire,
// so the Outcomes port answers only what the wire can carry.
func (d *Delivery) offer(ctx context.Context, pending Pending) (Offer, error) {
	receipt, err := d.service.offer(ctx, pending)
	if errors.Is(err, ErrNotReady) {
		return Offer{Pending: pending}, nil
	}
	if err != nil {
		return Offer{}, err
	}
	id := d.receiptIDs[pending.OperationID]
	if id == "" {
		if len(d.receipts) >= MaxAttempts {
			return Offer{}, ErrCapacity
		}
		id, err = d.dependencies.NewID()
		if err != nil || id == "" || d.receipts[id] != nil {
			return Offer{}, ErrFenced
		}
		d.receipts[id], d.receiptIDs[pending.OperationID] = receipt, id
	} else if d.receipts[id] != receipt {
		return Offer{}, ErrInvalid
	}
	return Offer{Pending: pending, ReceiptID: id, Outcome: receipt.Outcome(), Retention: receipt.Retention()}, nil
}

// reservation is the Outcomes port as the Service reaches it: only this owner's
// identity passes, and a dispatch only with the publication its Apply reserved.
// The Service calls it from inside a Delivery call, so it reads the reservations
// without taking Gate again.
type reservation struct{ delivery *Delivery }

func (r reservation) Execute(ctx context.Context, selected Selection, request EditInput) (*Outcome, error) {
	publication, ok := r.delivery.publications[selected.OperationID]
	if !ok || publication.Generation != strconv.FormatUint(selected.ComputerGeneration, 10) || !r.owns(selected) {
		return nil, ErrInvalid
	}
	request.Authority = publication
	return r.delivery.dependencies.Outcomes.Execute(ctx, selected, request)
}

// Observation needs no live publication or current generation.
func (r reservation) Observe(ctx context.Context, selected Selection, request Observation) (*Outcome, error) {
	if !r.owns(selected) {
		return nil, ErrInvalid
	}
	return r.delivery.dependencies.Outcomes.Observe(ctx, selected, request)
}

func (r reservation) owns(selected Selection) bool {
	identity := r.delivery.dependencies.Identity
	return selected.ProfileID == identity.ProfileID && selected.OwnerID == identity.OwnerID && selected.ComputerID == identity.ComputerID
}
