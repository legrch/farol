package delivery

import (
	"context"
	"errors"
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

var (
	errInvalid         = errors.New("settings_delivery_invalid")
	errConflict        = errors.New("settings_delivery_conflict")
	errConsumed        = errors.New("settings_delivery_attempt_consumed")
	errFenced          = errors.New("settings_delivery_publication_unknown")
	errNotWritten      = errors.New("settings_delivery_not_written")
	errNotReady        = errors.New("settings_delivery_result_not_ready")
	errCapacity        = errors.New("settings_delivery_retention_full")
	errEffectUnsettled = errors.New("settings_delivery_effect_unsettled")
)

const maxAttempts = 4096

// permit is an opaque live-owner capability. Copies and restored Pending
// values cannot mint execution. Its captured edit is never returned or persisted.
type permit struct {
	pending  delivery.Pending
	request  capability.EditInput
	consumed bool
}

func (p *permit) Binding() delivery.Pending {
	if p == nil {
		return delivery.Pending{}
	}
	return p.pending
}

type retention uint8

const (
	durable retention = iota + 1
	memoryOnly
)

// receipt binds the original pending, exact offered result and retention.
// Pointer identity is authority; ID is a bounded owner-local correlation
// projection ONLY. Root must correlate it within this live owner lifetime.
// A copied receipt or an ID from the wire cannot authorize ACK.
type receipt struct {
	id                      uint64
	pending                 delivery.Pending
	result                  mutation.Outcome
	retention               retention
	attempted, acknowledged bool
	ackErr                  error
}

func (r *receipt) ID() string {
	if r == nil {
		return ""
	}
	return strconv.FormatUint(r.id, 10)
}

func (r *receipt) Binding() delivery.Pending {
	if r == nil {
		return delivery.Pending{}
	}
	return r.pending
}

func (r *receipt) Outcome() *mutation.Outcome {
	if r == nil {
		return nil
	}
	return r.result.Clone()
}

func (r *receipt) Retention() retention {
	if r == nil {
		return 0
	}
	return r.retention
}

type attempt struct {
	binding   delivery.Pending
	permit    *permit
	result    *mutation.Outcome
	receipt   *receipt
	settled   bool
	uncertain bool
	// checkedAt is when its folder had last passed a check as its receipt was
	// acknowledged. over says that the folder passed another one since, or is no
	// longer approved: what the lost edit left there is known, or out of reach.
	checkedAt string
	over      bool
}

// owner holds the attempts of one lifetime.
type owner struct {
	identity                  delivery.Identity
	store                     repo.DeliveryStore
	outcomes                  capability.SettingsEdits
	clock                     port.Clock
	attempts                  map[string]*attempt
	publicationFence, retired bool
	nextReceipt               uint64
}

// newOwner injects all identity, storage, outcome and clock sources. The owner has
// no lock: the delivery calls it under its Gate alone.
// identity.Generation is ignored; current generation comes from a typed Load.
func newOwner(identity delivery.Identity, store repo.DeliveryStore, outcomes capability.SettingsEdits, clock port.Clock) (*owner, error) {
	if !identity.Valid() || store == nil || outcomes == nil || clock == nil {
		return nil, errInvalid
	}
	return &owner{identity: identity, store: store, outcomes: outcomes, clock: clock, attempts: make(map[string]*attempt)}, nil
}

func (s *owner) retain(a *attempt, out *mutation.Outcome) {
	a.result = out.Clone()
	a.settled = out.Settled()
	if !a.settled && out.Phase != "prepared" {
		a.uncertain = true
	}
}

func live(ctx context.Context) error {
	if ctx == nil {
		return errInvalid
	}
	return ctx.Err()
}

func (s *owner) writable(ctx context.Context) error {
	if s.publicationFence {
		return errFenced
	}
	if s.retired {
		return errEffectUnsettled
	}
	return live(ctx)
}

func (s *owner) selection(p delivery.Pending) capability.EditSelection {
	return capability.EditSelection{OperationID: p.OperationID, ProfileID: p.ProfileID, OwnerID: s.identity.OwnerID, ComputerID: s.identity.ComputerID, ComputerGeneration: p.ComputerGeneration}
}
