package delivery

import (
	"context"
	"errors"
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// DeliveryDependencies are selected by trusted composition. Gate serializes
// the Capability and ServiceGate the owner of the attempts built over it; they
// must be distinct, since the first is held while the second is asked.
type DeliveryDependencies struct {
	Identity    Identity // Generation is ignored; it comes from the first Load.
	Gate        Gate
	ServiceGate Gate
	Store       Store
	Outcomes    editor
	Clock       port.Clock
	NewID       func() (string, error)
}

// Capability correlates one lifetime of the transport with one owner of the
// attempts. It loads lazily and once, reserves the publication of every Apply,
// gives each offered Receipt one ID and freezes permanently for retirement.
// begin and execute stay within one Apply, so the host never owns an execution
// Permit.
//
// Every call runs under Gate, and so do the Store and Outcomes ports: neither
// they nor the Store's own transport may call back into the Capability.
type Capability struct {
	dependencies             DeliveryDependencies
	owner                    *owner
	initialAttempted, frozen bool
	initialErr               error
	publications             map[string]connector.Publication
	receipts                 map[string]*Receipt
	receiptIDs               map[string]string
}

// New returns a delivery that has read nothing yet.
func New(d DeliveryDependencies) (*Capability, error) {
	if d.Gate == nil || d.ServiceGate == nil || d.Store == nil || d.Outcomes == nil || d.Clock == nil || d.NewID == nil {
		return nil, ErrInvalid
	}
	return &Capability{dependencies: d, publications: make(map[string]connector.Publication), receipts: make(map[string]*Receipt), receiptIDs: make(map[string]string)}, nil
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
	if snapshot.Current.ProfileID != identity.ProfileID || snapshot.Current.OwnerID != identity.OwnerID || snapshot.Current.ComputerID != identity.ComputerID {
		d.initialAttempted, d.initialErr = true, ErrFenced
		return d.initialErr
	}
	attempts, err := newOwner(snapshot.Current, d.dependencies.Store, reservation{d}, d.dependencies.Clock, d.dependencies.ServiceGate)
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
	return errors.Is(err, ErrInvalid) || errors.Is(err, ErrConflict) || errors.Is(err, ErrFenced)
}

// offer registers one receipt ID per pending before the outcome crosses the wire,
// so the Outcomes port answers only what the wire can carry.
func (d *Capability) offer(ctx context.Context, pending Pending) (Offer, error) {
	receipt, err := d.owner.offer(ctx, pending)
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

// reservation is the Outcomes port as the owner of the attempts reaches it: only
// this identity passes, and a dispatch only with the publication its Apply
// reserved.
// It is called from inside a Capability call, so it reads the reservations
// without taking Gate again.
type reservation struct{ delivery *Capability }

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
